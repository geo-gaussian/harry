NR > 1 && $1 == name { found = 1 }
END { exit !found }
