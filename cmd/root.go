// Package cmd provides the main CLI interface for dnspyre.
package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/miekg/dns"
	"github.com/tantalor93/dnspyre/v3/pkg/dnsbench"
	"github.com/tantalor93/dnspyre/v3/pkg/printutils"
	"github.com/tantalor93/dnspyre/v3/pkg/reporter"
)

var (
	// Version is set during release of project during build process.
	Version string

	author = "Ondrej Benkovsky <obenky@gmail.com>"
)

var (
	pApp = kingpin.New("dnspyre", "A high QPS DNS benchmark.").Author(author)

	benchmark = dnsbench.Benchmark{}

	failConditions   []string
	batchServerLists []string
)

const (
	ioerrorFailCondition    = "ioerror"
	negativeFailCondition   = "negative"
	errorFailCondition      = "error"
	idmismatchFailCondition = "idmismatch"
)

func init() {
	pApp.Flag("server", "Server represents (plain DNS, DoT, DoH or DoQ) server, which will be benchmarked. "+
		"Format depends on the DNS protocol, that should be used for DNS benchmark. "+
		"For plain DNS (either over UDP or TCP) the format is <IP/host>[:port], if port is not provided then port 53 is used. "+
		"For DoT the format is <IP/host>[:port], if port is not provided then port 853 is used. "+
		"For DoH the format is https://<IP/host>[:port][/path] or http://<IP/host>[:port][/path], if port is not provided then either 443 or 80 port is used. If no path is provided, then /dns-query is used. "+
		"For DoQ the format is quic://<IP/host>[:port], if port is not provided then port 853 is used. "+
		"If no server is provided, then system resolver is used or 127.0.0.1").Short('s').StringVar(&benchmark.Server)

	pApp.Flag("batch-json", "Benchmark a comma-separated list of DNS servers sequentially and write a JSON report keyed by server.").
		PlaceHolder("SERVERS").StringsVar(&batchServerLists)

	pApp.Flag("type", "Query type. Repeatable flag. If multiple query types are specified then each query will be duplicated for each type.").
		Short('t').Default(dnsbench.DefaultQueryType).EnumsVar(&benchmark.Types, getSupportedDNSTypes()...)

	pApp.Flag("number", "How many times the provided queries are repeated. Note that the total number of queries issued = types*number*concurrency*len(queries).").
		Short('n').Int64Var(&benchmark.Count)

	pApp.Flag("concurrency", "Number of concurrent queries to issue.").
		Short('c').Default(fmt.Sprintf("%d", dnsbench.DefaultConcurrency)).Uint32Var(&benchmark.Concurrency)

	pApp.Flag("rate-limit", "Apply a global questions / second rate limit.").
		Short('l').Default("0").IntVar(&benchmark.Rate)

	pApp.Flag("rate-limit-worker", "Apply a questions / second rate limit for each concurrent worker specified by --concurrency option.").
		Default("0").IntVar(&benchmark.RateLimitWorker)

	pApp.Flag("query-per-conn", "Queries on a connection before creating a new one. 0: unlimited. Applicable for plain DNS and DoT, this option is not considered for DoH or DoQ.").
		Default("0").Int64Var(&benchmark.QperConn)

	pApp.Flag("recurse", "Allow DNS recursion. Enabled by default.").
		Short('r').Default("true").BoolVar(&benchmark.Recurse)

	pApp.Flag("probability", "Each provided hostname will be used with provided probability. Value 1 and above means that each hostname will be used by each concurrent benchmark goroutine. Useful for randomizing queries across benchmark goroutines.").
		Default(fmt.Sprintf("%.1f", dnsbench.DefaultProbability)).Float64Var(&benchmark.Probability)

	pApp.Flag("ednsopt", "code[:value], Specify EDNS option with code point code and optionally payload of value as a hexadecimal string. code must be an arbitrary numeric value.").
		StringVar(&benchmark.EdnsOpt)

	pApp.Flag("ecs", "Specify EDNS Client Subnet option in CIDR notation (e.g., '192.0.2.0/24' or '2001:db8::/32'). This is a more user-friendly alternative to --ednsopt for specifying ECS.").
		StringVar(&benchmark.Ecs)

	pApp.Flag("cookie", "Enable DNS cookies (RFC 7873). When enabled, an 8-byte client cookie is automatically added to each DNS request together with server cookie if available.").
		BoolVar(&benchmark.Cookie)

	pApp.Flag("dnssec", "Allow DNSSEC (sets DO bit for all DNS requests to 1)").BoolVar(&benchmark.DNSSEC)

	pApp.Flag("edns0", "Configures EDNS0 usage in DNS requests send by benchmark and configures EDNS0 buffer size to the specified value. "+
		fmt.Sprintf("When no value is provided with the flag, %d is used (per DNS Flag Day 2020). ", dnsbench.DefaultEdns0BufferSize)+
		"By default EDNS0 is disabled. Specifying 0 disables EDNS0.").
		Default("0").
		Uint16Var(&benchmark.Edns0)

	pApp.Flag("tcp", "Use TCP for DNS requests.").BoolVar(&benchmark.TCP)

	pApp.Flag("dot", "Use DoT (DNS over TLS) for DNS requests.").BoolVar(&benchmark.DOT)

	pApp.Flag("write", "write timeout.").Default(dnsbench.DefaultWriteTimeout.String()).
		DurationVar(&benchmark.WriteTimeout)

	pApp.Flag("read", "read timeout.").Default(dnsbench.DefaultReadTimeout.String()).
		DurationVar(&benchmark.ReadTimeout)

	pApp.Flag("connect", "connect timeout.").Default(dnsbench.DefaultConnectTimeout.String()).
		DurationVar(&benchmark.ConnectTimeout)

	pApp.Flag("request", "request timeout.").Default(dnsbench.DefaultRequestTimeout.String()).
		DurationVar(&benchmark.RequestTimeout)

	pApp.Flag("codes", "Enable counting DNS return codes. Enabled by default.").
		Default("true").BoolVar(&benchmark.Rcodes)

	pApp.Flag("min", "Minimum value for timing histogram.").PlaceHolder("0ms").DurationVar(&benchmark.HistMin)

	pApp.Flag("max", "Maximum value for timing histogram.").PlaceHolder(dnsbench.DefaultRequestTimeout.String()).
		DurationVar(&benchmark.HistMax)

	pApp.Flag("precision", "Significant figure for histogram precision.").
		Default(fmt.Sprintf("%d", dnsbench.DefaultHistPrecision)).IntVar(&benchmark.HistPre)

	pApp.Flag("distribution", "Display distribution histogram of timings to stdout. Enabled by default.").
		Default("true").BoolVar(&benchmark.HistDisplay)

	pApp.Flag("csv", "Export distribution to CSV.").
		PlaceHolder("PATH_TO_FILE").StringVar(&benchmark.Csv)

	pApp.Flag("json", "Report benchmark results as JSON.").BoolVar(&benchmark.JSON)

	pApp.Flag("silent", "Disable stdout.").BoolVar(&benchmark.Silent)

	pApp.Flag("color", "ANSI Color output. Enabled by default.").
		Default("true").BoolVar(&benchmark.Color)

	pApp.Flag("plot", "Plot benchmark results and export them to the directory.").
		PlaceHolder("PATH_TO_FOLDER").StringVar(&benchmark.PlotDir)

	pApp.Flag("plotf", "Format of graphs. Supported formats: svg, png and jpg.").
		Default(dnsbench.DefaultPlotFormat).EnumVar(&benchmark.PlotFormat, "svg", "png", "jpg")

	pApp.Flag("doh-method", "HTTP method to use for DoH requests. Supported values: get, post.").
		PlaceHolder(dnsbench.PostHTTPMethod).EnumVar(&benchmark.DohMethod, dnsbench.GetHTTPMethod, dnsbench.PostHTTPMethod)

	pApp.Flag("doh-protocol", "HTTP protocol to use for DoH requests. Supported values: 1.1, 2 and 3.").
		PlaceHolder(dnsbench.HTTP1Proto).EnumVar(&benchmark.DohProtocol, dnsbench.HTTP1Proto, dnsbench.HTTP2Proto, dnsbench.HTTP3Proto)

	pApp.Flag("insecure", "Disables server TLS certificate validation. Applicable for DoT, DoH and DoQ.").
		BoolVar(&benchmark.Insecure)

	pApp.Flag("duration", "Specifies for how long the benchmark should be executing, the benchmark will run for the specified time "+
		"while sending DNS requests in an infinite loop based on the data source. After running for the specified duration, the benchmark is canceled. "+
		"This option is exclusive with --number option. The duration is specified in GO duration format e.g. 10s, 15m, 1h.").
		Short('d').DurationVar(&benchmark.Duration)

	pApp.Flag("progress", "Controls whether the progress bar is shown. Enabled by default.").
		Default("true").BoolVar(&benchmark.ProgressBar)

	pApp.Flag("fail", "Controls conditions upon which the dnspyre will exit with a non-zero exit code. Repeatable flag. "+
		"Supported options are 'ioerror' (fail if there is at least 1 IO error), 'negative' (fail if there is at least 1 negative DNS answer), "+
		"'error' (fail if there is at least 1 error DNS response), 'idmismatch' (fail there is at least 1 ID mismatch between DNS request and response).").
		PlaceHolder("CONDITION").
		EnumsVar(&failConditions, ioerrorFailCondition, negativeFailCondition, errorFailCondition, idmismatchFailCondition)

	pApp.Flag("log-requests", "Controls whether the Benchmark requests are logged. Requests are logged into the file specified by --log-requests-path flag. Disabled by default.").
		BoolVar(&benchmark.RequestLogEnabled)

	pApp.Flag("log-requests-path", "Specifies path to the file, where the request logs will be logged. If the file exists, the logs will be appended to the file. "+
		"If the file does not exist, the file will be created.").
		Default(dnsbench.DefaultRequestLogPath).StringVar(&benchmark.RequestLogPath)

	pApp.Flag("separate-worker-connections", "Controls whether the concurrent workers will try to share connections to the server or not. When enabled "+
		"the workers will use separate connections. Disabled by default.").
		BoolVar(&benchmark.SeparateWorkerConnections)

	pApp.Flag("request-delay", "Configures delay to be added before each request done by worker. Delay can be either constant or randomized. "+
		"Constant delay is configured as single duration <GO duration> (e.g. 500ms, 2s, etc.). Randomized delay is configured as interval of "+
		"two durations <GO duration>-<GO duration> (e.g. 1s-2s, 500ms-2s, etc.), where the actual delay is random value from the interval that "+
		"is randomized after each request.").Default("0s").StringVar(&benchmark.RequestDelay)

	pApp.Flag("prometheus", "Enables Prometheus metrics endpoint on the specified address. For example :8080 or localhost:8080. The endpoint is available at /metrics path.").
		PlaceHolder("ADDRESS").StringVar(&benchmark.PrometheusMetricsAddr)

	pApp.Flag("pprof", "Enables Go pprof profiling HTTP endpoint on the specified address. For example :6060 or localhost:6060. "+
		"The profiling information (heap, goroutine, CPU profiles, etc.) is available at /debug/pprof/ path.").
		PlaceHolder("ADDRESS").StringVar(&benchmark.PprofAddr)

	pApp.Arg("queries", "Queries to issue. It can be a local file referenced using @<file-path>, for example @data/2-domains. "+
		"It can also be resource accessible using HTTP, like https://raw.githubusercontent.com/Tantalor93/dnspyre/master/data/1000-domains, in that "+
		"case, the file will be downloaded and saved in-memory. "+
		"These data sources can be combined, for example \"google.com @data/2-domains https://raw.githubusercontent.com/Tantalor93/dnspyre/master/data/2-domains\". "+
		"If not provided, default list of domains will be used.").
		StringsVar(&benchmark.Queries)

	info, ok := debug.ReadBuildInfo()
	if ok && len(Version) == 0 {
		Version = info.Main.Version
	}
}

// Execute starts main logic of command.
func Execute() {
	pApp.Version(Version)
	kingpin.MustParse(pApp.Parse(preprocessArgs(os.Args[1:])))
	if code := executeBenchmark(); code != 0 {
		os.Exit(code)
	}
}

func executeBenchmark() int {
	sigsInt := make(chan os.Signal, 8)
	signal.Notify(sigsInt, syscall.SIGINT)
	defer func() {
		signal.Stop(sigsInt)
		close(sigsInt)
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_, ok := <-sigsInt
		if !ok {
			// standard exit based on channel close
			return
		}
		cancel()

		if _, ok := <-sigsInt; ok {
			os.Exit(1)
		}
	}()

	if len(batchServerLists) != 0 {
		err := runBatchBenchmark(ctx, batchServerLists, benchmark, failConditions, os.Stdout, os.Stderr)
		if err != nil {
			printutils.ErrFprintf(os.Stderr, "Batch benchmark failed: %s\n", err.Error())
			return 1
		}
		return 0
	}

	start := time.Now()
	res, err := benchmark.Run(ctx)
	end := time.Now()

	if err != nil {
		printutils.ErrFprintf(os.Stderr, "There was an error while starting benchmark: %s\n", err.Error())
		return 1
	}

	if err := reporter.PrintReport(&benchmark, res, start, end.Sub(start)); err != nil {
		printutils.ErrFprintf(os.Stderr, "There was an error while printing report: %s\n", err.Error())
		return 1
	}

	if firstFailedCondition(&benchmark, res, failConditions) != "" {
		return 1
	}
	return 0
}

func firstFailedCondition(b *dnsbench.Benchmark, stats []*dnsbench.ResultStats, conditions []string) string {
	if len(conditions) == 0 {
		return ""
	}
	counters := reporter.Merge(b, stats).Counters
	counts := map[string]int64{
		ioerrorFailCondition:    counters.IOError,
		negativeFailCondition:   counters.Negative,
		errorFailCondition:      counters.Error,
		idmismatchFailCondition: counters.IDmismatch,
	}
	for _, condition := range conditions {
		if counts[condition] > 0 {
			return condition
		}
	}
	return ""
}

func getSupportedDNSTypes() []string {
	keys := make([]string, 0, len(dns.StringToType))
	for k := range dns.StringToType {
		keys = append(keys, k)
	}
	return keys
}

// preprocessArgs transforms bare --edns0 (no value) into --edns0=<DefaultEdns0BufferSize>
// so that kingpin's Uint16Var does not require an explicit value. When the token
// immediately following --edns0 looks like a uint16, it is left alone and kingpin
// consumes it as the flag value in the normal way.
func preprocessArgs(args []string) []string {
	result := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--edns0" {
			nextIsValue := i+1 < len(args) && len(args[i+1]) > 0 && args[i+1][0] != '-' && isUint16(args[i+1])
			if !nextIsValue {
				result = append(result, fmt.Sprintf("--edns0=%d", dnsbench.DefaultEdns0BufferSize))
				continue
			}
		}
		result = append(result, arg)
	}
	return result
}

func isUint16(s string) bool {
	_, err := strconv.ParseUint(s, 10, 16)
	return err == nil
}
