package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tantalor93/dnspyre/v3/pkg/dnsbench"
)

func TestBatchReportKeepsResultsWhenATargetFails(t *testing.T) {
	goodServer := startBatchDNSServer(t, dns.RcodeSuccess)
	negativeServer := startBatchDNSServer(t, dns.RcodeNameError)
	const invalidServer = "http://["

	parseArgs(t, []string{
		"--batch-json", goodServer + "," + invalidServer,
		"--batch-json", negativeServer,
		"--fail=negative", "--number=1", "--no-progress", "example.org",
	})

	var output bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := runBatchBenchmark(ctx, batchServerLists, benchmark, failConditions, &output, io.Discard)
	require.ErrorContains(t, err, invalidServer)
	require.ErrorContains(t, err, negativeServer+": matched --fail=negative")

	var reports map[string]struct {
		TotalRequests          int64 `json:"totalRequests"`
		TotalNegativeResponses int64 `json:"totalNegativeResponses"`
	}
	require.NoError(t, json.Unmarshal(output.Bytes(), &reports))
	assert.Len(t, reports, 2)
	assert.EqualValues(t, 1, reports[goodServer].TotalRequests)
	assert.EqualValues(t, 1, reports[negativeServer].TotalRequests)
	assert.EqualValues(t, 1, reports[negativeServer].TotalNegativeResponses)
}

func TestBatchRejectsIncompatibleFlags(t *testing.T) {
	for _, flag := range []string{"--server=127.0.0.1", "--csv=report.csv", "--plot=plots", "--silent"} {
		t.Run(flag, func(t *testing.T) {
			parseArgs(t, []string{"--batch-json=127.0.0.1", flag})
			var output bytes.Buffer
			err := runBatchBenchmark(t.Context(), batchServerLists, benchmark, nil, &output, io.Discard)
			require.ErrorContains(t, err, "--batch-json cannot be used with")
			assert.Empty(t, output.String())
		})
	}
}

func TestParseBatchServers(t *testing.T) {
	servers, err := parseBatchServers([]string{" 127.0.0.1 , tls://localhost", "127.0.0.1,quic://localhost"})
	require.NoError(t, err)
	assert.Equal(t, []string{"127.0.0.1", "tls://localhost", "quic://localhost"}, servers)

	for _, list := range []string{"", "127.0.0.1,", "tls://"} {
		_, err := parseBatchServers([]string{list})
		require.ErrorContains(t, err, "requires a server address")
	}
}

func TestBatchCancellationWithoutResults(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var output bytes.Buffer
	err := runBatchBenchmark(ctx, []string{"127.0.0.1"}, dnsbench.Benchmark{}, nil, &output, io.Discard)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, output.String())
}

func startBatchDNSServer(t *testing.T, rcode int) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	started := make(chan struct{})
	server := &dns.Server{
		PacketConn:        conn,
		NotifyStartedFunc: func() { close(started) },
		Handler: dns.HandlerFunc(func(w dns.ResponseWriter, req *dns.Msg) {
			resp := new(dns.Msg)
			resp.SetRcode(req, rcode)
			if rcode == dns.RcodeSuccess {
				resp.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{Name: req.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET},
					A:   net.IPv4(192, 0, 2, 1),
				}}
			}
			_ = w.WriteMsg(resp)
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.ActivateAndServe() }()
	select {
	case <-started:
		t.Cleanup(func() {
			assert.NoError(t, server.Shutdown())
			assert.NoError(t, <-done)
		})
	case err := <-done:
		t.Fatalf("start test DNS server: %v", err)
	}
	return conn.LocalAddr().String()
}
