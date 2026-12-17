package command

import "testing"

func TestSystemShorthandFlags(t *testing.T) {
	cases := []struct {
		name   string
		checks []string
	}{
		{name: "info", checks: []string{"format"}},
		{name: "inspect", checks: []string{"format", "size"}},
		{name: "search", checks: []string{"filter", "format", "limit", "no-trunc"}},
		{name: "login", checks: []string{"password", "password-stdin", "username"}},
		{name: "logout", checks: nil},
	}
	commands := map[string]struct{ has func(string) bool }{
		"info":    {has: func(flag string) bool { return hasFlag(infoCommand, flag) }},
		"inspect": {has: func(flag string) bool { return hasFlag(inspectCommand, flag) }},
		"search":  {has: func(flag string) bool { return hasFlag(searchCommand, flag) }},
		"login":   {has: func(flag string) bool { return hasFlag(loginCommand, flag) }},
		"logout":  {has: func(flag string) bool { return hasFlag(logoutCommand, flag) }},
	}
	for _, testCase := range cases {
		for _, flag := range testCase.checks {
			if !commands[testCase.name].has(flag) {
				t.Errorf("%s shorthand missing --%s flag", testCase.name, flag)
			}
		}
	}
	for _, name := range []string{"info", "inspect", "login", "logout", "search"} {
		if !hasSubcommand(rootCommand, name) {
			t.Errorf("system shorthand %q not registered on rootCommand", name)
		}
	}
}
