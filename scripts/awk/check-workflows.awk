/^[[:space:]]*(-[[:space:]]+)?run:[[:space:]]*/ {
	value = $0
	sub(/^[[:space:]]*(-[[:space:]]+)?run:[[:space:]]*/, "", value)
	if (value == "" || value ~ /^[|>]/) {
		printf "FAIL: %s:%d: workflow run must be one command or script invocation\n", f, NR
	} else if (value ~ /&&|\|\||;/) {
		printf "FAIL: %s:%d: workflow run must not chain shell commands\n", f, NR
	}
}
