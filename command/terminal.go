package command

// stdinIsTerminal reports whether standard input is a terminal. It is a seam
// so command tests never need a real terminal.
var stdinIsTerminal = stdinIsTerminalOS
