function dirname(path,   parts, n) {
	n = split(path, parts, "/")
	if (n <= 1) {
		return "."
	}
	sub("/" parts[n] "$", "", path)
	return path
}

function source_line(path, wanted,   local, current, text) {
	local = path
	sub("^" module "/", "", local)
	current = 0
	while ((getline text < local) > 0) {
		current++
		if (current == wanted) {
			close(local)
			return text
		}
	}
	close(local)
	return ""
}

function is_generated(path,   local, line) {
	if (path ~ /(_gen|_generated)\.go$/ ||
	    path ~ /(^|\/)zz_generated[^\/]*\.go$/ ||
	    path ~ /\.pb\.go$/) {
		return 1
	}
	local = path
	sub("^" module "/", "", local)
	if ((getline line < local) > 0) {
		close(local)
		if (line ~ /^\/\/ Code generated .* DO NOT EDIT\.$/) {
			return 1
		}
	}
	return 0
}

FILENAME == ARGV[1] {
	# go tool cover -func output: file:line:\tfunction\tpercentage
	if ($1 == "total:") {
		next
	}
	split($1, location, ":")
	file = location[1]
	line = location[2] + 0
	if (starts[file] == "") {
		starts[file] = line
	} else {
		starts[file] = starts[file] " " line
	}
	if (index(source_line(file, line), "osExecRunner") > 0) {
		excluded[file SUBSEP line] = 1
	}
	next
}

/^#/ {
	next
}

{
	split($1, location, ":")
	file = location[1]
	package = dirname(file)
	if (file == module "/main.go" || is_generated(file)) {
		next
	}

	split(location[2], ranges, ",")
	split(ranges[1], begin, ".")
	block = begin[1] + 0

	best = -1
	count = split(starts[file], values, " ")
	for (i = 1; i <= count; i++) {
		candidate = values[i] + 0
		if (candidate <= block && candidate > best) {
			best = candidate
		}
	}
	if (best >= 0 && excluded[file SUBSEP best]) {
		next
	}

	statements = $2 + 0
	total[package] += statements
	if ($3 + 0 > 0) {
		hit[package] += statements
	}
	seen[package] = 1
}

END {
	failed = 0
	for (package in seen) {
		if (total[package] > 0 && hit[package] < total[package]) {
			printf "FAIL %s: %.1f%% (%d/%d statements)\n", package,
			    100 * hit[package] / total[package], hit[package], total[package]
			failed = 1
		}
	}
	if (failed) {
		print "Coverage gate failed: every included package must reach 100%." > "/dev/stderr"
		exit 1
	}
	print "Coverage gate passed: every included package reaches 100% statement coverage."
}
