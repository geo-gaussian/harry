/harry/ { next }
/10\.1\.10\.0\/24/ { next }
BEGIN {
  pass_out = "^[[:space:]]*pass[[:space:]]+out[[:space:]]+on[[:space:]]+" \
    "[^[:space:]]+[[:space:]]+inet[[:space:]]+from[[:space:]]+any[[:space:]]+to[[:space:]]+" \
    "any[[:space:]]+keep[[:space:]]+state[[:space:]]*$"
}
$0 ~ pass_out { next }
{ print }
