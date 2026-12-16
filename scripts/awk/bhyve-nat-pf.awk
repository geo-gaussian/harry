{ print }
/rdr-anchor "harry-potter\/\*"/ && !done {
	print "nat on " ext " from " net " to any -> (" ext ")"
	done = 1
}
