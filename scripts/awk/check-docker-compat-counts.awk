/^\|/ {
	status = $3
	gsub(/^[ \t]+|[ \t]+$/, "", status)
	if (status == "Status" || status ~ /^:---/) {
		next
	}
	if (status == "Supported") {
		supported++
	} else if (status == "Partial") {
		partial++
	} else if (status == "Planned") {
		planned++
	} else {
		printf "unknown compatibility status %s\n", status > "/dev/stderr"
		bad = 1
	}
}
END {
	if (bad) {
		exit 2
	}
	print supported + 0, partial + 0, planned + 0
}
