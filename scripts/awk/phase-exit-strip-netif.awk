/^# BEGIN harry$/ { skip=1; next }
/^# END harry$/ { skip=0; next }
!skip { print }
