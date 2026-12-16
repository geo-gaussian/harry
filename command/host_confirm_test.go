package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read boom") }

func newConfirmerTestCommand(in string) (*cobra.Command, *bytes.Buffer) {
	cmd := &cobra.Command{Use: "test"}
	buffer := &bytes.Buffer{}
	cmd.SetIn(strings.NewReader(in))
	cmd.SetOut(buffer)
	return cmd, buffer
}

func TestSetupConfirmerTerminalAndPrompt(t *testing.T) {
	cmd, buffer := newConfirmerTestCommand("yes\n")
	confirmer := newSetupConfirmer(cmd, true)
	confirmer.isTerminal = func() bool { return true }
	if !confirmer.IsTerminal() {
		t.Fatal("IsTerminal() = false")
	}

	ok, err := confirmer.Confirm(context.Background(),
		[]string{"check one"}, []string{"change one"}, []string{"warn one"})
	if err != nil {
		t.Fatalf("Confirm error: %v", err)
	}
	if !ok {
		t.Fatal("Confirm returned false for yes")
	}
	output := buffer.String()
	for _, want := range []string{
		"check: check one\n",
		"warning: warn one\n",
		"would change: change one\n",
		"Apply these changes? [y/N]: ",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
}

func TestSetupConfirmerResponses(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{input: "y\n", want: true},
		{input: " Y \n", want: true},
		{input: "yes\n", want: true},
		{input: "n\n", want: false},
		{input: "\n", want: false},
		{input: "yes", want: true},
	}
	for _, testCase := range cases {
		cmd, buffer := newConfirmerTestCommand(testCase.input)
		confirmer := newSetupConfirmer(cmd, false)
		ok, err := confirmer.Confirm(context.Background(), nil, []string{"change one"}, nil)
		if err != nil {
			t.Fatalf("Confirm(%q) error: %v", testCase.input, err)
		}
		if ok != testCase.want {
			t.Errorf("Confirm(%q) = %v, want %v", testCase.input, ok, testCase.want)
		}
		if !strings.Contains(buffer.String(), "change: change one\n") {
			t.Errorf("Confirm(%q) output = %q", testCase.input, buffer.String())
		}
	}
}

func TestSetupConfirmerErrors(t *testing.T) {
	cmd, _ := newConfirmerTestCommand("y\n")
	confirmer := newSetupConfirmer(cmd, false)
	confirmer.in = failingReader{}
	if _, err := confirmer.Confirm(context.Background(), nil, nil, nil); err == nil ||
		!strings.Contains(err.Error(), "read boom") {
		t.Fatalf("Confirm read error = %v", err)
	}

	cmd, _ = newConfirmerTestCommand("y\n")
	confirmer = newSetupConfirmer(cmd, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := confirmer.Confirm(ctx, nil, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Confirm cancelled error = %v", err)
	}
}
