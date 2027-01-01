package ops

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func jailFakeStream(input string) *fakeImageStream {
	return &fakeImageStream{input: bytes.NewBufferString(input)}
}
func jailStreamCtx(stream *fakeImageStream) context.Context {
	if stream == nil {
		return context.Background()
	}
	return helper.WithRequestStream(context.Background(), stream)
}
func streamData(frames []protocol.StreamFrame, channel protocol.Channel) string {
	var out bytes.Buffer
	for _, frame := range frames {
		if frame.Channel == channel {
			out.Write(frame.Data)
		}
	}
	return out.String()
}
func TestJailHandlerExecAndAttachStreams(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{execCode: 4, execStdout: "out", execStderr: "err"}
	registry, _, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	stream := jailFakeStream("")
	result, err := jailDispatch(t, registry, jailStreamCtx(stream), 1000, "jail.exec",
		helper.JailExecParams{Ref: "demo", Command: []string{"/bin/echo", "hi"}})
	if err != nil || result.(helper.JailExitResult).ExitCode != 4 ||
		streamData(stream.frames, protocol.ChannelStdout) != "out" ||
		streamData(stream.frames, protocol.ChannelStderr) != "err" || len(stream.frames) != 4 {
		t.Fatalf("exec = %+v, %v frames=%+v", result, err, stream.frames)
	}
	input := jailFakeStream("input")
	result, err = jailDispatch(t, registry, jailStreamCtx(input), 1000, "jail.exec",
		helper.JailExecParams{
			Ref: "demo", Command: []string{"/bin/cat"}, Attached: true,
		})
	if err != nil || backend.execStdin == nil || string(backend.execStdin) != "input" ||
		input.readerChannel != protocol.ChannelStdin || input.readerStream != jailOperationStream {
		t.Fatalf("attached exec = %+v, %v stdin=%q", result, err, backend.execStdin)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.exec",
		helper.JailExecParams{Ref: "demo", Command: []string{"true"}}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("exec without stream = %v", err)
	}
	invalid := []struct {
		params helper.JailExecParams
		ctx    context.Context
	}{
		{helper.JailExecParams{Ref: "bad name", Command: []string{"true"}}, jailStreamCtx(jailFakeStream(""))},
		{helper.JailExecParams{Ref: "demo", Command: []string{"bad\x1b"}}, jailStreamCtx(jailFakeStream(""))},
	}
	for _, tc := range invalid {
		if _, err := jailDispatch(t, registry, tc.ctx, 1000, "jail.exec", tc.params); err == nil {
			t.Fatalf("invalid exec accepted: %+v", tc.params)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.exec", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("exec decode = %v", err)
	}
	backend.execErr = errors.New("exec")
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.exec",
		helper.JailExecParams{Ref: "demo", Command: []string{"true"}}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("exec backend error = %v", err)
	}
	backend.execErr = nil
	closeServer := jailFakeStream("")
	closeServer.sendErr = errors.New("send")
	backend.execHook = func(_ io.Reader, stdout, _ io.Writer) (int, error) {
		_, _ = stdout.Write([]byte("data"))
		return 0, nil
	}
	if _, err := jailDispatch(t, registry, jailStreamCtx(closeServer), 1000, "jail.exec",
		helper.JailExecParams{Ref: "demo", Command: []string{"true"}}); err == nil {
		t.Fatal("stdout stream send error ignored")
	}
	stderrClose := jailFakeStream("")
	stderrClose.sendErr = errors.New("send")
	stderrClose.failAfter = 2
	backend.execHook = nil
	backend.execStdout = "out"
	backend.execStderr = ""
	if _, err := jailDispatch(t, registry, jailStreamCtx(stderrClose), 1000, "jail.exec",
		helper.JailExecParams{Ref: "demo", Command: []string{"true"}}); err == nil {
		t.Fatal("stderr stream close error ignored")
	}
	backend = &handlerFakeJail{}
	registry, _, _ = jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	attachStream := jailFakeStream("shell")
	result, err = jailDispatch(t, registry, jailStreamCtx(attachStream), 1000, "jail.attach",
		helper.JailAttachParams{Ref: "demo"})
	if err != nil || result.(helper.JailExitResult).ExitCode != 0 ||
		backend.execParams.Command[0] != "/bin/sh" || !backend.execParams.Attached {
		t.Fatalf("attach = %+v, %v params=%+v", result, err, backend.execParams)
	}
	noStdin := jailFakeStream("")
	if _, err := jailDispatch(t, registry, jailStreamCtx(noStdin), 1000, "jail.attach",
		helper.JailAttachParams{Ref: "demo", NoStdin: true}); err != nil ||
		backend.execParams.Command[1] != "-c" || backend.execParams.Attached {
		t.Fatalf("no-stdin attach = %v params=%+v", err, backend.execParams)
	}
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.attach",
		helper.JailAttachParams{Ref: "bad name"}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid attach = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.attach", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("attach decode = %v", err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.attach",
		helper.JailAttachParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("attach without stream = %v", err)
	}
	foreignRegistry, foreignFramework, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	saveJailRecords(t, foreignFramework, jailOwnershipRecord("a1b2c3d4e5", "demo", 2000))
	_, err = jailDispatch(t, foreignRegistry, jailStreamCtx(jailFakeStream("")), 1000,
		"jail.exec", helper.JailExecParams{Ref: "demo", Command: []string{"true"}})
	if errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign exec = %v", err)
	}
}
func TestJailHandlerTopStreamsAndErrors(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{topCode: 3, topStderr: "warn", topOutput: "pid\n"}
	registry, framework, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	stream := jailFakeStream("")
	result, err := jailDispatch(t, registry, jailStreamCtx(stream), 1000, "jail.top",
		helper.JailTopParams{Ref: "demo", Args: []string{"-ax"}})
	top := result.(helper.JailTopResult)
	if err != nil || top.ExitCode != 3 || top.Stderr != "warn" ||
		streamData(stream.frames, protocol.ChannelStdout) != "pid\n" ||
		backend.topArgs[0] != "-ax" {
		t.Fatalf("top = %+v, %v params=%+v", top, err, backend.topParams)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.top",
		helper.JailTopParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("top without stream = %v", err)
	}
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.top",
		helper.JailTopParams{Ref: "demo", Args: []string{"--bad"}}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid top args = %v", err)
	}
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.top",
		helper.JailTopParams{Ref: "bad name"}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid top ref = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.top", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("top decode = %v", err)
	}
	backend.topErr = errors.New("top")
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.top",
		helper.JailTopParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("top backend error = %v", err)
	}
	backend.topErr = nil
	backend.topOutput = "pid"
	closeErr := jailFakeStream("")
	closeErr.sendErr = errors.New("send")
	if _, err := jailDispatch(t, registry, jailStreamCtx(closeErr), 1000, "jail.top",
		helper.JailTopParams{Ref: "demo"}); err == nil {
		t.Fatal("top stream write error ignored")
	}
	backend.topOutput = ""
	closeErr = jailFakeStream("")
	closeErr.sendErr = errors.New("send")
	if _, err := jailDispatch(t, registry, jailStreamCtx(closeErr), 1000, "jail.top",
		helper.JailTopParams{Ref: "demo"}); err == nil {
		t.Fatal("top stream close error ignored")
	}
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 2000))
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.top",
		helper.JailTopParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign top = %v", err)
	}
}

func TestValidateJailExecCommand(t *testing.T) {
	if err := validateJailExecCommand(nil); err == nil {
		t.Fatal("empty exec command accepted")
	}
	if err := validateJailExecCommand([]string{"/bin/sh", "-c", "line one\n\tline two\r\n"}); err != nil {
		t.Fatalf("multi-line exec command rejected: %v", err)
	}
	if err := validateJailExecCommand([]string{"bad\x00"}); err == nil {
		t.Fatal("exec command with NUL accepted")
	}
}
