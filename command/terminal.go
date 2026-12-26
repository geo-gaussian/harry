package command

// stdinIsTerminal and stdoutIsTerminal report whether standard input/output
// are terminals. They are seams so command tests never need a real terminal.
var (
	stdinIsTerminal  = stdinIsTerminalOS
	stdoutIsTerminal = stdoutIsTerminalOS
)
