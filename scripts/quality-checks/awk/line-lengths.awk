function columns(line,    i, byte, col) {
	col = 0
	for (i = 1; i <= length(line); i++) {
		byte = substr(line, i, 1)
		if (byte == "\t") {
			col += tab_width - (col % tab_width)
		} else if (index(continuation_bytes, byte) == 0) {
			col++
		}
	}
	return col
}
BEGIN {
	if (tab_width <= 0) {
		tab_width = 2
	}
	for (i = 128; i <= 191; i++) {
		continuation_bytes = continuation_bytes sprintf("%c", i)
	}
}
{
	if (columns($0) > limit) {
		violations++
	}
}
END {
	print violations + 0
}
