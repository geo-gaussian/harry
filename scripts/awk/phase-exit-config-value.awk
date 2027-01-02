# Read one dotted YAML key from the phase-exit nested configuration file.
# Usage: awk -v key=paths.state -f phase-exit-config-value.awk FILE
function trim(s) { sub(/^[[:space:]]+/, "", s); sub(/[[:space:]]+$/, "", s); return s }
/^[[:space:]]*#/ || /^[[:space:]]*$/ { next }
{
  depth = int((match($0, /[^[:space:]]/) - 1) / 2)
  line = trim($0); colon = index(line, ":"); if (!colon) next
  name = trim(substr(line, 1, colon - 1)); value = trim(substr(line, colon + 1))
  gsub(/^["']|["']$/, "", value); parts[depth] = name; delete parts[depth + 1]
  path = parts[0]; for (i = 1; i <= depth; i++) if (parts[i] != "") path = path "." parts[i]
  if (path == key && value != "") { print value; exit }
}
