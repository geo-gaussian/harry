{ print }
/rdr-anchor "harry\/\*"/ && !done {
	print "nat on " ext " from " net " to any -> (" ext ")"
	done = 1
}
