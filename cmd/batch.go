package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/tantalor93/dnspyre/v3/pkg/dnsbench"
	"github.com/tantalor93/dnspyre/v3/pkg/reporter"
)

func runBatchBenchmark(ctx context.Context, serverLists []string, benchmark dnsbench.Benchmark, conditions []string, output, diagnostics io.Writer) error {
	switch {
	case benchmark.Server != "":
		return errors.New("--batch-json cannot be used with --server")
	case benchmark.Csv != "":
		return errors.New("--batch-json cannot be used with --csv")
	case benchmark.PlotDir != "":
		return errors.New("--batch-json cannot be used with --plot")
	case benchmark.Silent:
		return errors.New("--batch-json cannot be used with --silent")
	}
	servers, err := parseBatchServers(serverLists)
	if err != nil {
		return err
	}

	benchmark.JSON = true
	benchmark.Writer = diagnostics
	benchmark.ErrWriter = diagnostics
	results := make(map[string]json.RawMessage, len(servers))
	var failures []error
	for _, server := range servers {
		if ctx.Err() != nil {
			break
		}
		target := benchmark
		target.Server = server
		if address, ok := strings.CutPrefix(server, "tls://"); ok {
			target.Server = address
			target.DOT = true
		}

		start := time.Now()
		stats, err := target.Run(ctx)
		duration := time.Since(start)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", server, err))
			continue
		}

		var report bytes.Buffer
		reportConfig := target
		reportConfig.Writer = &report
		if err := reporter.PrintReport(&reportConfig, stats, start, duration); err != nil {
			failures = append(failures, fmt.Errorf("%s: write report: %w", server, err))
			continue
		}
		results[server] = report.Bytes()
		if condition := firstFailedCondition(&target, stats, conditions); condition != "" {
			failures = append(failures, fmt.Errorf("%s: matched --fail=%s", server, condition))
		}
	}

	if len(results) != 0 {
		encoder := json.NewEncoder(output)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(results); err != nil {
			failures = append(failures, fmt.Errorf("write batch report: %w", err))
		}
	}
	return errors.Join(append(failures, ctx.Err())...)
}

func parseBatchServers(serverLists []string) ([]string, error) {
	var servers []string
	seen := make(map[string]bool)
	for _, list := range serverLists {
		for server := range strings.SplitSeq(list, ",") {
			server = strings.TrimSpace(server)
			if server == "" || server == "tls://" {
				return nil, errors.New("--batch-json requires a server address for each list entry")
			}
			if !seen[server] {
				servers = append(servers, server)
				seen[server] = true
			}
		}
	}
	return servers, nil
}
