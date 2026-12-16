/harry-potter/ { next }
/10\.1\.10\.0\/24/ { next }
/^[[:space:]]*pass[[:space:]]+out[[:space:]]+on[[:space:]]+[^[:space:]]+[[:space:]]+inet[[:space:]]+from[[:space:]]+any[[:space:]]+to[[:space:]]+any[[:space:]]+keep[[:space:]]+state[[:space:]]*$/ { next }
{ print }
