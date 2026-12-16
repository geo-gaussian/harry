$1 == key ":" {
	value = $2
	gsub(/["\047]/, "", value)
	print value
	exit
}
