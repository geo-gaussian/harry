/^# BEGIN harry-potter$/ { skip=1; next }
/^# END harry-potter$/ { skip=0; next }
!skip { print }
