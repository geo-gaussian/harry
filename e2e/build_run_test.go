//go:build freebsd

package e2e

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

// TestBuildNetworkRunAndCache exercises a network-dependent RUN on a clean
// filesystem seed image, verifies the resolver and ephemeral build resources
// are cleaned up, and confirms a repeated build is a cache hit without running
// the build jail.
func TestBuildNetworkRunAndCache(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 8, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	proxyListener, err := net.Listen("tcp4", net.JoinHostPort(env.gateway, "0"))
	if err != nil {
		t.Fatalf("starting local HTTP server: %v", err)
	}
	proxyPort := proxyListener.Addr().(*net.TCPAddr).Port
	httpServer := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, "ok")
	})}
	go func() { _ = httpServer.Serve(proxyListener) }()
	t.Cleanup(func() { _ = httpServer.Close() })
	startBuildTestDNS(t, env.gateway)

	resolverPath := "/etc/resolv.conf"
	originalResolver, originalErr := os.ReadFile(resolverPath)
	t.Cleanup(func() {
		if originalErr == nil {
			_ = os.WriteFile(resolverPath, originalResolver, 0o644)
			return
		}
		_ = os.Remove(resolverPath)
	})
	if err := os.WriteFile(resolverPath, []byte("nameserver "+env.gateway+"\n"), 0o644); err != nil {
		t.Fatalf("writing temporary host resolver: %v", err)
	}

	contextDir := t.TempDir()
	jailfile := fmt.Sprintf("FROM freebsd:14.5-RELEASE\n"+
		"RUN /usr/bin/fetch -q -o /tmp/hp-build-probe http://build-e2e.test:%d/probe\n", proxyPort)
	if err := os.WriteFile(filepath.Join(contextDir, "Jailfile"), []byte(jailfile), 0o600); err != nil {
		t.Fatalf("writing Jailfile: %v", err)
	}

	first := runQuickstartCLI(ctx, t, cli, env.config, "build", "-t", "build-e2e:latest", contextDir)
	requireQuickstartExit(t, first, "first build")
	requireQuickstartOutput(t, first.stdout, "built build-e2e:latest@sha256:")

	images, err := state.New(env.dataDir).LoadImages(ctx)
	if err != nil {
		t.Fatalf("loading images after first build: %v", err)
	}
	var built jail.Image
	for _, record := range images.Images {
		if strings.HasPrefix(record.Identity, "build-e2e:latest@") {
			built = record
		}
	}
	if built.Kind != jail.ImageBuilt || len(built.Layers) == 0 || built.Dataset == "" {
		t.Fatalf("built image = %+v", built)
	}
	requireNoBuildResources(t, ctx, env)

	layerCount := len(images.Layers)
	eventsBefore := len(loadFailureEvents(t, env.dataDir))
	second := runQuickstartCLI(ctx, t, cli, env.config, "build", "-t", "build-e2e:latest", contextDir)
	requireQuickstartExit(t, second, "second build")
	requireQuickstartOutput(t, second.stdout, "built "+built.Identity)

	imagesAfter, err := state.New(env.dataDir).LoadImages(ctx)
	if err != nil {
		t.Fatalf("loading images after cache hit: %v", err)
	}
	if len(imagesAfter.Layers) != layerCount || len(imagesAfter.Images) != len(images.Images) {
		t.Errorf("cache hit changed state: layers %d->%d images %d->%d",
			layerCount, len(imagesAfter.Layers), len(images.Images), len(imagesAfter.Images))
	}
	newEvents := loadFailureEvents(t, env.dataDir)[eventsBefore:]
	foundHit, foundStep := false, false
	for _, event := range newEvents {
		if event.Action == state.ActionBuildHit {
			foundHit = true
		}
		if event.Action == state.ActionBuildStep {
			foundStep = true
		}
	}
	if !foundHit || foundStep {
		t.Errorf("cache hit events: hit=%v step=%v events=%+v", foundHit, foundStep, newEvents)
	}
	requireNoBuildResources(t, ctx, env)

	rmi := runQuickstartCLI(ctx, t, cli, env.config, "rmi", "build-e2e:latest")
	requireQuickstartExit(t, rmi, "rmi built image")
	imagesAfterRMI, err := state.New(env.dataDir).LoadImages(ctx)
	if err != nil {
		t.Fatalf("loading images after rmi: %v", err)
	}
	if len(imagesAfterRMI.Layers) != 0 {
		t.Errorf("layers after rmi = %+v", imagesAfterRMI.Layers)
	}
	names, err := zfs.New(h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing datasets after rmi: %v", err)
	}
	layerPrefix := env.datasetRoot + "/layers/"
	for _, name := range names {
		if strings.HasPrefix(name, layerPrefix) {
			t.Errorf("layer dataset %s remains after rmi", name)
		}
	}
}

func requireNoBuildResources(t *testing.T, ctx context.Context, env *failureEnvironment) {
	t.Helper()
	runtimes, err := jail.New(env.h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing jails after build: %v", err)
	}
	for _, runtime := range runtimes {
		if strings.HasPrefix(runtime.Name, "hp-build-") {
			t.Fatalf("ephemeral build jail %s remains", runtime.Name)
		}
	}
	builds, err := state.New(env.dataDir).LoadBuilds(ctx)
	if err != nil {
		t.Fatalf("loading builds: %v", err)
	}
	if len(builds.Builds) != 0 {
		t.Fatalf("build transactions remain: %+v", builds.Builds)
	}
	entries, err := os.ReadDir(filepath.Join(env.dataDir, "build"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading build config directory: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".conf") {
			t.Fatalf("build config %s remains", entry.Name())
		}
	}
	ifconfig := runHostCommand(ctx, t, env.h, "/sbin/ifconfig", env.interfaceName)
	if strings.Contains(ifconfig, "10.97.9.2") {
		t.Fatalf("ephemeral build address remains:\n%s", ifconfig)
	}
}

func startBuildTestDNS(t *testing.T, gateway string) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", net.JoinHostPort(gateway, "53"))
	if err != nil {
		t.Fatalf("starting local test DNS server: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	address := net.ParseIP(gateway).To4()
	if address == nil {
		t.Fatalf("gateway %q is not IPv4", gateway)
	}
	go func() {
		buffer := make([]byte, 512)
		for {
			n, remote, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}
			if response := buildTestDNSResponse(buffer[:n], address); response != nil {
				_, _ = conn.WriteTo(response, remote)
			}
		}
	}()
}

func buildTestDNSResponse(query []byte, address []byte) []byte {
	if len(query) < 12 || binary.BigEndian.Uint16(query[4:6]) != 1 {
		return nil
	}
	offset := 12
	for offset < len(query) && query[offset] != 0 {
		offset += int(query[offset]) + 1
	}
	questionEnd := offset + 5
	if offset >= len(query) || questionEnd > len(query) {
		return nil
	}
	response := append([]byte(nil), query[:questionEnd]...)
	binary.BigEndian.PutUint16(response[2:4], 0x8180)
	binary.BigEndian.PutUint16(response[6:8], 1)
	binary.BigEndian.PutUint16(response[8:10], 1)
	binary.BigEndian.PutUint16(response[10:12], 0)
	response = append(response, 0xC0, 0x0C, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x3C, 0x00, 0x04)
	return append(response, address[0], address[1], address[2], address[3])
}
