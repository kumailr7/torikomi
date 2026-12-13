package gate

import "testing"

func plan(actions string, importing bool) string {
	imp := "null"
	if importing {
		imp = `{"id":"x"}`
	}
	return `{"resource_changes":[{"address":"aws_vpc.a","change":{"actions":` + actions + `,"before":{"cidr":"a","tags":"1"},"after":{"cidr":"b","tags":"1"},"importing":` + imp + `}}]}`
}

func TestParsePlan(t *testing.T) {
	cases := []struct {
		name    string
		actions string
		imp     bool
		mode    Mode
		green   bool
	}{
		{"noop", `["no-op"]`, false, Discovery, true},
		{"update", `["update"]`, false, Discovery, false},
		{"create", `["create"]`, false, Discovery, false},
		{"delete", `["delete"]`, false, Discovery, false},
		{"replace", `["delete","create"]`, false, Discovery, false},
		{"replace-create-first", `["create","delete"]`, false, Discovery, false},
		{"import ok", `["no-op"]`, true, Import, true},
		{"import mode but not importing", `["no-op"]`, false, Import, false},
		{"import with change", `["update"]`, true, Import, false},
	}
	for _, c := range cases {
		g, err := ParsePlan([]byte(plan(c.actions, c.imp)), []string{"aws_vpc.a"}, c.mode)
		if err != nil {
			t.Fatal(err)
		}
		if g.Green != c.green {
			t.Errorf("%s: green=%v want %v (%v)", c.name, g.Green, c.green, g.Problems)
		}
	}
}

func TestReplaceCountsAsDestroy(t *testing.T) {
	g, _ := ParsePlan([]byte(plan(`["delete","create"]`, false)), nil, Discovery)
	if g.Destroy != 1 || g.Add != 1 {
		t.Errorf("replace must count add and destroy, got %+v", g)
	}
}

func TestProblemsNeverContainValues(t *testing.T) {
	js := `{"resource_changes":[{"address":"x.y","change":{"actions":["update"],"before":{"password":"OLD-SECRET"},"after":{"password":"NEW-SECRET"}}}]}`
	g, _ := ParsePlan([]byte(js), nil, Discovery)
	for _, p := range g.Problems {
		if contains(p, "SECRET") {
			t.Errorf("leaked value: %s", p)
		}
	}
	if len(g.Problems) != 1 || !contains(g.Problems[0], "password") {
		t.Errorf("should name the attribute: %v", g.Problems)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestValidationFixes(t *testing.T) {
	out := "Error: enable_lni_at_device_index must not be zero, got 0\n\n  with aws_subnet.tfer--s1,\n  on resources.tf line 5, in resource \"aws_subnet\" \"tfer--s1\":\n   5:   enable_lni_at_device_index       = \"0\"\n\nError: bad\n\n  with aws_dynamodb_table.tfer--t,\n  on resources.tf line 14, in resource \"aws_dynamodb_table\" \"tfer--t\":\n  14:     recovery_period_in_days = 0\n"
	f := validationFixes(out)
	if len(f) != 1 || f[0].Address != "aws_subnet.tfer--s1" || f[0].Attr != "enable_lni_at_device_index" || !f[0].Remove {
		t.Fatalf("got %+v (nested attributes must be left for a human)", f)
	}
}

func TestClientSideOnlyDriftIsClean(t *testing.T) {
	js := `{"resource_changes":[{"address":"aws_security_group.a","change":{"actions":["update"],"before":{"revoke_rules_on_delete":null,"timeouts":null,"name":"x"},"after":{"revoke_rules_on_delete":false,"timeouts":{},"name":"x"}}}]}`
	g, _ := ParsePlan([]byte(js), nil, Discovery)
	if !g.Green || g.Change != 0 || len(g.Notes) != 1 {
		t.Errorf("client-side-only drift should be clean with a note: %+v", g)
	}
	js2 := `{"resource_changes":[{"address":"aws_security_group.a","change":{"actions":["update"],"before":{"revoke_rules_on_delete":null,"name":"x"},"after":{"revoke_rules_on_delete":false,"name":"y"}}}]}`
	if g, _ := ParsePlan([]byte(js2), nil, Discovery); g.Green {
		t.Error("a real attribute change must still block")
	}
}
