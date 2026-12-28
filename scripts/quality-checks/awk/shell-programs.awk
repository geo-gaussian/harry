BEGIN {
	command_pattern = "(^|[[:space:];|&(])(awk|sed|perl|python|python3|ruby|node)[[:space:]]"
	shell_pattern = "(^|[[:space:];|&(])(sh|bash|dash|zsh)[[:space:]]+-c[[:space:]]"
}
{
	line = $0
	if (line !~ command_pattern && line !~ shell_pattern) {
		next
	}
	if (line ~ /<<-?[[:space:]]*[A-Za-z_]/) {
		printf "FAIL: %s:%d: shell script must not feed an inline program through a heredoc\n", f, NR
		next
	}
	temp = line
	single = gsub(/'/, "'", temp)
	temp = line
	double = gsub(/"/, "\"", temp)
	if (single % 2 == 1 || (single == 0 && double % 2 == 1)) {
		format = "FAIL: %s:%d: multi-line inline filter/program must live in a standalone file " \
			"and use -f/-c\n"
		printf format, f, NR
	}
}
