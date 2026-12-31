package build

import (
	"io"
	"strings"
	"sync"
	"unicode/utf8"
)

type runOutput struct {
	mu     sync.Mutex
	emit   func(ProgressEvent) error
	step   int
	total  int
	stdout *runChannel
	stderr *runChannel
	failed error
	detail []byte
}

type runChannel struct {
	output    *runOutput
	stream    string
	redactor  envRedactor
	sanitizer outputSanitizer
	line      []byte
	truncated bool
	active    bool
}

func (c *runChannel) write(data []byte) (int, error) {
	o := c.output
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.failed != nil {
		return 0, o.failed
	}
	if err := c.feed(data, false); err != nil {
		o.failed = err
		return 0, err
	}
	return len(data), nil
}

func (c *runChannel) feed(data []byte, eof bool) error {
	if err := c.redactor.feed(data, eof, func(redacted []byte) error {
		return c.sanitizer.write(redacted, false, c.acceptRune)
	}); err != nil {
		return err
	}
	if !eof {
		return nil
	}
	// EOF flushing only emits spaces for pending CR or escape state, which
	// line assembly cannot reject.
	_ = c.sanitizer.write(nil, true, c.acceptRune)
	if !c.active {
		return nil
	}
	return c.finishLine()
}

func (c *runChannel) acceptRune(r rune) error {
	if r == '\n' {
		return c.finishLine()
	}
	c.active = true
	if c.truncated {
		return nil
	}
	width := utf8.RuneLen(r)
	if len(c.line)+width > maxRunLineBytes {
		c.truncated = true
		return nil
	}
	c.line = utf8.AppendRune(c.line, r)
	return nil
}

func (c *runChannel) finishLine() error {
	data, truncated := boundedRunLine(c.line, c.truncated)
	c.line = c.line[:0]
	c.truncated = false
	c.active = false
	if c.stream == "stderr" {
		c.output.captureStderr(data)
	}
	return c.output.emit(ProgressEvent{
		Type: ProgressTypeLog, Step: c.output.step, Total: c.output.total,
		Stream: c.stream, Data: data, Truncated: truncated,
	})
}

func newRunOutput(step, total int, env map[string]string,
	emit func(ProgressEvent) error) *runOutput {
	secrets := newEnvRedactor(env)
	output := &runOutput{emit: emit, step: step, total: total}
	output.stdout = &runChannel{output: output, stream: ProgressStreamStdout, redactor: secrets}
	output.stderr = &runChannel{output: output, stream: ProgressStreamStderr, redactor: secrets}
	return output
}

func (o *runOutput) stdoutWriter() io.Writer { return runChannelWriter{channel: o.stdout} }
func (o *runOutput) stderrWriter() io.Writer { return runChannelWriter{channel: o.stderr} }

type runChannelWriter struct{ channel *runChannel }

func (w runChannelWriter) Write(data []byte) (int, error) { return w.channel.write(data) }

func (o *runOutput) finish() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.failed != nil {
		return o.failed
	}
	for _, channel := range []*runChannel{o.stdout, o.stderr} {
		if err := channel.feed(nil, true); err != nil {
			o.failed = err
			return err
		}
	}
	return nil
}

func (o *runOutput) captureStderr(data string) {
	if len(o.detail) >= maxBoundedOutput {
		return
	}
	remaining := maxBoundedOutput - len(o.detail)
	piece := data
	if len(piece) > remaining {
		piece = truncateUTF8(piece, remaining)
	}
	o.detail = append(o.detail, piece...)
	if len(piece) < len(data) || len(o.detail) >= maxBoundedOutput {
		return
	}
	o.detail = append(o.detail, '\n')
}

func (o *runOutput) stderrDetail() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.TrimSpace(string(o.detail))
}
