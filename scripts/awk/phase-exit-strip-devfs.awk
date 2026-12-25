/^# BEGIN harry$/ { skip=1; next }
/^# END harry$/ { skip=0; next }
/^[[:space:]]*\[harry=[0-9]+\][[:space:]]*$/ { skip=1; next }
skip {
	if ($0 ~ /^[[:space:]]*$/) { next }
	if ($0 ~ /^[[:space:]]*add include \$devfsrules_hide_all[[:space:]]*$/ ||
	    $0 ~ /^[[:space:]]*add include \$devfsrules_unhide_basic[[:space:]]*$/ ||
	    $0 ~ /^[[:space:]]*add include \$devfsrules_unhide_login[[:space:]]*$/) { next }
	skip=0
}
{ print }
