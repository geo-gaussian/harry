NR > 1 && $1 == name && /Running|Stopping|Locked/ { found = 1 }
END { exit !found }
