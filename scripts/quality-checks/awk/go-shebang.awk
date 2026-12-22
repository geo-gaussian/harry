index($0, "#!/") > 0 || $0 ~ /#![[:space:]]+\// {
	printf "FAIL: %s:%d: Go source must not embed a shebang; use a script or template file\n", f, NR
}
