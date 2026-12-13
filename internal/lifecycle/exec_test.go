package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func execJail(id, name string, state jail.State) jail.Jail {
	return jail.Jail{ID: id, Name: name, State: state}
}

func TestExecRunsCommandInRunningJail(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	jails := &fakeRunJail{execResult: runner.Result{Stdout: []byte("out"), Stderr: []byte("err")}}
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, jails)

	var stdout, stderr bytes.Buffer
	code, err := service.Exec(context.Background(), "demo", []string{"sh", "-c", "echo out"}, false, &stdout, &stderr)
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if code != 0 {
		t.Errorf("code = %d, want 0", code)
	}
	if jails.execCalls != 1 || jails.execRef != "demo" || jails.execAttached {
		t.Errorf("exec call = %+v", jails)
	}
	if strings.Join(jails.execCommand, " ") != "sh -c echo out" {
		t.Errorf("command = %v", jails.execCommand)
	}
	if stdout.String() != "out" || stderr.String() != "err" {
		t.Errorf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

func TestExecMatchesByID(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	jails := &fakeRunJail{}
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, jails)

	var stdout, stderr bytes.Buffer
	if _, err := service.Exec(context.Background(), "a1b2c3d4e5", []string{"true"}, false, &stdout, &stderr); err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if jails.execRef != "demo" {
		t.Errorf("exec ref = %q, want demo", jails.execRef)
	}
}

func TestExecPropagatesExitCode(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	jails := &fakeRunJail{execResult: runner.Result{ExitCode: 7}}
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, jails)

	var stdout, stderr bytes.Buffer
	code, err := service.Exec(context.Background(), "demo", []string{"false"}, false, &stdout, &stderr)
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if code != 7 {
		t.Errorf("code = %d, want 7", code)
	}
}

func TestExecAcceptsEmptyOutput(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, &fakeRunJail{})

	var stdout, stderr bytes.Buffer
	code, err := service.Exec(context.Background(), "demo", []string{"true"}, false, &stdout, &stderr)
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if code != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestExecRejectsStoppedJail(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateStopped)
	jails := &fakeRunJail{}
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, jails)

	var stdout, stderr bytes.Buffer
	_, err := service.Exec(context.Background(), "demo", []string{"true"}, false, &stdout, &stderr)
	if !errors.Is(err, ErrJailNotRunning) {
		t.Fatalf("Exec error = %v, want ErrJailNotRunning", err)
	}
	if jails.execCalls != 0 {
		t.Errorf("exec calls = %d, want 0", jails.execCalls)
	}
}

func TestExecRejectsUnknownJail(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, &fakeRunJail{})

	var stdout, stderr bytes.Buffer
	_, err := service.Exec(context.Background(), "missing", []string{"true"}, false, &stdout, &stderr)
	if !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("Exec error = %v, want ErrJailNotFound", err)
	}
}

func TestExecRejectsAmbiguousReference(t *testing.T) {
	records := []jail.Jail{
		execJail("same", "first", jail.StateRunning),
		execJail("second", "same", jail.StateRunning),
	}
	service := NewExec(&stubReconciler{records: records}, &fakeRunJail{})

	var stdout, stderr bytes.Buffer
	_, err := service.Exec(context.Background(), "same", []string{"true"}, false, &stdout, &stderr)
	if !errors.Is(err, ErrJailAmbiguous) {
		t.Fatalf("Exec error = %v, want ErrJailAmbiguous", err)
	}
}

func TestExecRejectsInvalidArguments(t *testing.T) {
	service := NewExec(&stubReconciler{}, &fakeRunJail{})
	cases := []struct {
		name    string
		ref     string
		command []string
	}{
		{name: "empty ref", ref: "", command: []string{"true"}},
		{name: "blank ref", ref: "  ", command: []string{"true"}},
		{name: "empty command", ref: "demo", command: nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			_, err := service.Exec(context.Background(), testCase.ref, testCase.command, false, &stdout, &stderr)
			if !errors.Is(err, jail.ErrInvalidParams) {
				t.Fatalf("Exec error = %v, want ErrInvalidParams", err)
			}
		})
	}
}

func TestExecReportsReconcileFailure(t *testing.T) {
	boom := errors.New("reconcile")
	service := NewExec(&stubReconciler{err: boom}, &fakeRunJail{})

	var stdout, stderr bytes.Buffer
	_, err := service.Exec(context.Background(), "demo", []string{"true"}, false, &stdout, &stderr)
	if !errors.Is(err, boom) {
		t.Fatalf("Exec error = %v, want boom", err)
	}
}

func TestExecReportsHostFailure(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	boom := errors.New("jexec")
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, &fakeRunJail{execErr: boom})

	var stdout, stderr bytes.Buffer
	_, err := service.Exec(context.Background(), "demo", []string{"true"}, false, &stdout, &stderr)
	if !errors.Is(err, boom) {
		t.Fatalf("Exec error = %v, want boom", err)
	}
}

type execFailingWriter struct{}

func (execFailingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestExecReportsStdoutWriteFailure(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, &fakeRunJail{
		execResult: runner.Result{Stdout: []byte("out")},
	})

	_, err := service.Exec(context.Background(), "demo", []string{"true"}, false, execFailingWriter{}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("Exec returned no error")
	}
}

func TestExecReportsStderrWriteFailure(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, &fakeRunJail{
		execResult: runner.Result{Stderr: []byte("err")},
	})

	_, err := service.Exec(context.Background(), "demo", []string{"true"}, false, &bytes.Buffer{}, execFailingWriter{})
	if err == nil {
		t.Fatal("Exec returned no error")
	}
}

func TestExecAttachesWithoutCapturingOutput(t *testing.T) {
	record := execJail("a1b2c3d4e5", "demo", jail.StateRunning)
	jails := &fakeRunJail{execResult: runner.Result{Stdout: []byte("out"), Stderr: []byte("err"), ExitCode: 5}}
	service := NewExec(&stubReconciler{records: []jail.Jail{record}}, jails)

	var stdout, stderr bytes.Buffer
	code, err := service.Exec(context.Background(), "demo", []string{"sh"}, true, &stdout, &stderr)
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if code != 5 {
		t.Errorf("code = %d, want 5", code)
	}
	if !jails.execAttached {
		t.Error("Exec did not attach")
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("attached exec captured stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}
