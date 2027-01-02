# Render the phase-exit configuration and helper policy templates.
# Usage: awk -v state=... -v logpath=... -v iface=... -v dataset=... \
#   -v runtime=... -v caps=... -f phase-exit-config-render.awk TEMPLATE
/^  state:/ { print "  state: " state; next }
/^  log:/ { print "  log: " logpath; next }
/^  published-interface:/ { print "  published-interface: " iface; next }
/^  allowed_capabilities:/ { print "  allowed_capabilities: [" caps "]"; next }
/^  datasets:/ { print "  datasets: [" dataset "]"; next }
/^  runtime_dirs:/ { print "  runtime_dirs: [" runtime "]"; next }
/^  published_interfaces:/ { print "  published_interfaces: [" iface "]"; next }
{ print }
