package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"reflect"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/host"
)

type hostTestConfirmer struct {
	terminal bool
	answer   bool
	err      error
	calls    int
	checks   []string
	changes  []string
}

func (c *hostTestConfirmer) IsTerminal() bool { return c.terminal }
func (c *hostTestConfirmer) Confirm(
	_ context.Context, checks, changes, _ []string,
) (bool, error) {
	c.calls++
	c.checks, c.changes = checks, changes
	return c.answer, c.err
}

func hostTestClient(t *testing.T, handler func(protocol.Request) (string, error)) (
	*HostClient, *[]string,
) {
	t.Helper()
	var operations []string
	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		operations = append(operations, request.Operation)
		result, err := handler(request)
		if err != nil {
			detail, _ := protocol.AsErrorDetail(err)
			writeProto(conn, protocol.Response{
				Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID, Error: &detail,
			})
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			OK: true, Result: json.RawMessage(result),
		})
	})
	hostClient, err := NewHostClient(client)
	if err != nil {
		t.Fatal(err)
	}
	return hostClient, &operations
}

func TestHostClientProbeAndSetup(t *testing.T) {
	if _, err := NewHostClient(nil); err == nil {
		t.Fatal("nil client accepted")
	}
	hostClient, operations := hostTestClient(t, func(request protocol.Request) (string, error) {
		switch request.Operation {
		case "host.probe":
			return `{"installed_kernel":"14.5-RELEASE-p5","running_kernel":"14.5-RELEASE",` +
				`"installed_userland":"14.5-RELEASE","machine":"amd64","warnings":["old kernel"]}`, nil
		case "host.setup.plan":
			return `{"checks":["host"],"changes":["create lo1"],"warnings":["warn"]}`, nil
		case "host.setup.apply":
			return `{"checks":[],"changes":[],"warnings":[]}`, nil
		default:
			return `{}`, nil
		}
	})
	version, err := hostClient.Probe(context.Background())
	if err != nil || version.InstalledKernel != "14.5-RELEASE-p5" || version.Machine != "amd64" ||
		len(version.Warnings) != 1 {
		t.Fatalf("Probe = %+v, %v", version, err)
	}
	options := host.SetupOptions{
		DatasetRoot: "zroot/harry", Loopback: "lo1", Subnet: "10.0.0.0/24", DataDir: "/var/db/harry",
		Anchor: "harry", PFConfPath: "/etc/pf.conf", DevfsRulesPath: "/etc/devfs.rules", Force: true,
	}
	report, err := hostClient.PlanSetup(context.Background(), options)
	if err != nil || !reflect.DeepEqual(report.Checks, []string{"host"}) ||
		!reflect.DeepEqual(report.Changes, []string{"create lo1"}) {
		t.Fatalf("PlanSetup = %+v, %v", report, err)
	}
	report, err = hostClient.ApplySetup(context.Background(), options)
	if err != nil || len(report.Changes) != 0 {
		t.Fatalf("ApplySetup = %+v, %v", report, err)
	}
	if !reflect.DeepEqual(*operations, []string{"host.probe", "host.setup.plan", "host.setup.apply"}) {
		t.Fatalf("operations = %v", *operations)
	}
	errorClient, _ := hostTestClient(t, func(protocol.Request) (string, error) {
		return "", protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "bad setup"}
	})
	if _, err := errorClient.Probe(context.Background()); err == nil {
		t.Fatal("Probe ignored error")
	}
	if _, err := errorClient.PlanSetup(context.Background(), options); err == nil {
		t.Fatal("PlanSetup ignored error")
	}
	if _, err := errorClient.ApplySetup(context.Background(), options); err == nil {
		t.Fatal("ApplySetup ignored error")
	}
}

func TestHostSetupAdapter(t *testing.T) {
	if _, err := NewHostSetupAdapter(nil, nil); err == nil {
		t.Fatal("nil setup client accepted")
	}
	plan := `{"checks":["check"],"changes":["change"],"warnings":[]}`
	newAdapter := func(t *testing.T, confirmer host.Confirmer, applyErr error) (*HostSetupAdapter, *[]string) {
		hostClient, operations := hostTestClient(t, func(request protocol.Request) (string, error) {
			if request.Operation == "host.setup.apply" && applyErr != nil {
				return "", applyErr
			}
			return plan, nil
		})
		adapter, err := NewHostSetupAdapter(hostClient, confirmer)
		if err != nil {
			t.Fatal(err)
		}
		return adapter, operations
	}
	options := host.SetupOptions{DryRun: true, Yes: true}
	adapter, operations := newAdapter(t, nil, nil)
	report, err := adapter.Setup(context.Background(), options)
	if err != nil || len(report.Changes) != 1 || !reflect.DeepEqual(*operations, []string{"host.setup.plan"}) {
		t.Fatalf("dry-run yes = %+v %v %v", report, err, *operations)
	}
	options.DryRun, options.Yes = false, true
	adapter, operations = newAdapter(t, nil, nil)
	if _, err := adapter.Setup(context.Background(), options); err != nil ||
		!reflect.DeepEqual(*operations, []string{"host.setup.plan", "host.setup.apply"}) {
		t.Fatalf("apply yes = %v %v", err, *operations)
	}
	adapter, _ = newAdapter(t, nil, errors.New("apply failed"))
	if _, err := adapter.Setup(context.Background(), options); err == nil {
		t.Fatal("apply error ignored")
	}
	confirmer := &hostTestConfirmer{terminal: true, answer: true}
	adapter, operations = newAdapter(t, confirmer, nil)
	report, err = adapter.Setup(context.Background(), host.SetupOptions{})
	if err != nil || confirmer.calls != 1 || len(confirmer.changes) != 1 || len(report.Changes) != 1 ||
		!reflect.DeepEqual(*operations, []string{"host.setup.plan", "host.setup.apply"}) {
		t.Fatalf("interactive apply = %+v %v calls=%d ops=%v", report, err, confirmer.calls, *operations)
	}
	confirmer = &hostTestConfirmer{terminal: true, answer: true}
	adapter, operations = newAdapter(t, confirmer, nil)
	if _, err := adapter.Setup(context.Background(), host.SetupOptions{DryRun: true}); err != nil ||
		!reflect.DeepEqual(*operations, []string{"host.setup.plan"}) {
		t.Fatalf("interactive dry-run = %v %v", err, *operations)
	}
	confirmer = &hostTestConfirmer{terminal: false, answer: true}
	adapter, _ = newAdapter(t, confirmer, nil)
	if _, err := adapter.Setup(context.Background(), host.SetupOptions{}); !errors.Is(err, host.ErrConfirmationRequired) {
		t.Fatalf("nonterminal = %v", err)
	}
	confirmer = &hostTestConfirmer{terminal: true, answer: false}
	adapter, _ = newAdapter(t, confirmer, nil)
	if _, err := adapter.Setup(context.Background(), host.SetupOptions{}); !errors.Is(err, host.ErrDeclined) {
		t.Fatalf("declined = %v", err)
	}
	confirmer = &hostTestConfirmer{terminal: true, answer: true, err: errors.New("prompt")}
	adapter, _ = newAdapter(t, confirmer, nil)
	if _, err := adapter.Setup(context.Background(), host.SetupOptions{}); err == nil {
		t.Fatal("confirm error ignored")
	}
	planError, _ := hostTestClient(t, func(protocol.Request) (string, error) {
		return "", protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "plan failed"}
	})
	adapter, _ = NewHostSetupAdapter(planError, &hostTestConfirmer{terminal: true, answer: true})
	if _, err := adapter.Setup(context.Background(), host.SetupOptions{}); err == nil {
		t.Fatal("plan error ignored")
	}
}
