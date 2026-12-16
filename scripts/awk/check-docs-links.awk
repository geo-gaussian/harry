function emit(line, text,    rest, start, end, target) {
	while ((start = index(text, "](")) > 0) {
		rest = substr(text, start + 2)
		end = index(rest, ")")
		if (end == 0) {
			return
		}
		target = substr(rest, 1, end - 1)
		sub(/[ \t]+"[^"]*"[ \t]*$/, "", target)
		if (target != "") {
			printf "%s\t%s\t%s\n", file, line, target
		}
		text = substr(rest, end + 1)
	}
}
{
	line++
	if ($0 ~ /^[ \t]*```/) {
		fence = !fence
		next
	}
	if (fence) {
		next
	}
	emit(line, $0)
}
