/^\t/ {
	if ($0 ~ /\\[[:space:]]*$/) {
		printf "FAIL: %s:%d: Makefile recipe must not use line continuation\n", f, NR
	}
	if ($0 ~ /<<-?[[:space:]]*[A-Za-z_]/) {
		printf "FAIL: %s:%d: Makefile recipe must not embed a heredoc\n", f, NR
	}
	if ($0 ~ /^[[:space:]]*[@+-]?[[:space:]]*(if|for|while|until|case|function)[[:space:]]/) {
		printf "FAIL: %s:%d: Makefile recipe must not embed a shell control block\n", f, NR
	}
	if ($0 ~ /&&|\|\||;/) {
		printf "FAIL: %s:%d: Makefile recipe must invoke one command\n", f, NR
	}
}
