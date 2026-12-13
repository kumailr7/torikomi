package analyze

import (
	"encoding/json"
	"strings"
	"testing"

	"tf-importium/internal/model"
)

func build(t *testing.T) *model.Checklist {
	t.Helper()
	cl, err := Build(model.Session{Provider: "aws", SourceDir: "../../testdata/aws-sample"})
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func TestRiskRules(t *testing.T) {
	cl := build(t)
	want := map[string]model.Risk{
		"aws_db_instance.tfer--prod-db":        model.RiskHigh,
		"aws_kms_key.tfer--key-1":              model.RiskHigh,
		"aws_s3_bucket.tfer--acme-prod-assets": model.RiskHigh,
		"aws_route53_zone.tfer--Z123ABC":       model.RiskHigh,
		"aws_vpc.tfer--vpc-0aaa1111":           model.RiskLow,
		"aws_iam_role.tfer--app-role":          model.RiskMedium,
	}
	for addr, risk := range want {
		r := cl.Resource(addr)
		if r == nil {
			t.Fatalf("missing %s", addr)
		}
		if r.Risk != risk {
			t.Errorf("%s: risk %s, want %s (%v)", addr, r.Risk, risk, r.Reasons)
		}
	}
}

func TestDefaultsSkippedAndUnknownReviewed(t *testing.T) {
	cl := build(t)
	for _, a := range []string{"aws_vpc.tfer--vpc-0def0000", "aws_security_group.tfer--default-sg-0eee5555", "aws_iam_service_linked_role.tfer--slr"} {
		if r := cl.Resource(a); r == nil || r.Disposition != model.Skip {
			t.Errorf("%s should be skipped", a)
		}
	}
	if r := cl.Resource("aws_mystery_thing.tfer--m"); r.Disposition != model.Review {
		t.Errorf("unknown type must need review, got %s", r.Disposition)
	}
}

func TestDependenciesAcrossDirs(t *testing.T) {
	cl := build(t)
	inst := cl.Resource("aws_instance.tfer--i-0fff6666")
	deps := strings.Join(inst.DependsOn, ",")
	for _, w := range []string{"aws_subnet.tfer--subnet-0bbb2222", "aws_security_group.tfer--sg-0ddd4444", "aws_iam_role.tfer--app-role"} {
		if !strings.Contains(deps, w) {
			t.Errorf("instance should depend on %s, has %s", w, deps)
		}
	}
	vpc := cl.Resource("aws_vpc.tfer--vpc-0aaa1111")
	if len(vpc.UsedBy) < 3 {
		t.Errorf("vpc should be used by subnets and sg, got %v", vpc.UsedBy)
	}
}

func TestOrderingNeverImportsBeforeDependency(t *testing.T) {
	cl := build(t)
	stepOf := map[string]int{}
	for i, s := range cl.Steps {
		for _, a := range s.Resources {
			stepOf[a] = i
		}
	}
	for _, r := range cl.Resources {
		if r.Disposition == model.Skip {
			continue
		}
		for _, d := range r.DependsOn {
			di, ok := stepOf[d]
			if !ok {
				continue // dependency was skipped (a default)
			}
			if di > stepOf[r.Address] {
				t.Errorf("%s (step %d) is before its dependency %s (step %d)", r.Address, stepOf[r.Address]+1, d, di+1)
			}
		}
	}
}

func TestHighRiskGetsOwnStep(t *testing.T) {
	cl := build(t)
	for _, s := range cl.Steps {
		if s.Risk == model.RiskHigh && len(s.Resources) != 1 {
			t.Errorf("high-risk step %d has %d resources", s.ID, len(s.Resources))
		}
	}
}

func TestSecretsNeverLeave(t *testing.T) {
	cl := build(t)
	db := cl.Resource("aws_db_instance.tfer--prod-db")
	if db.Attrs["password"] != Mask || db.Redactions == 0 {
		t.Errorf("password not masked: %q", db.Attrs["password"])
	}
	inst := cl.Resource("aws_instance.tfer--i-0fff6666")
	if inst.Attrs["user_data"] != Mask {
		t.Errorf("user_data not masked")
	}
	b, _ := jsonOf(cl)
	for _, leak := range []string{"hunter2-real", "AKIAABCDEFGHIJKLMNOP"} {
		if strings.Contains(b, leak) {
			t.Errorf("checklist leaks %q", leak)
		}
	}
}

func TestRedactValuePatterns(t *testing.T) {
	got, n := Redact(map[string]string{"note": "key AKIAABCDEFGHIJKLMNOP here", "name": "ok", "db_password": "x"})
	if n != 2 || got["name"] != "ok" {
		t.Errorf("got %v n=%d", got, n)
	}
}

func TestStateV3(t *testing.T) {
	js := `{"version":3,"modules":[{"resources":{"aws_vpc.tfer--v":{"type":"aws_vpc","primary":{"id":"vpc-1234567","attributes":{"id":"vpc-1234567","cidr_block":"10.0.0.0/8"}}}}}]}`
	rs, err := parseState([]byte(js), "d")
	if err != nil || len(rs) != 1 || rs[0].Name != "tfer--v" || rs[0].ID != "vpc-1234567" {
		t.Fatalf("v3 parse: %v %+v", err, rs)
	}
}

func jsonOf(cl *model.Checklist) (string, error) {
	b, err := json.Marshal(cl)
	return string(b), err
}

func TestStateV4AttributesFlat(t *testing.T) {
	js := `{"version":4,"resources":[{"mode":"managed","type":"aws_db_instance","name":"tfer--db","instances":[{"attributes_flat":{"id":"db-1234567","password":"hunter2","engine":"postgres"}}]}]}`
	rs, err := parseState([]byte(js), "d")
	if err != nil || len(rs) != 1 || rs[0].ID != "db-1234567" {
		t.Fatalf("attributes_flat parse: %v %+v", err, rs)
	}
	flat := map[string]string{}
	flatten("", rs[0].Attrs, flat)
	if safe, n := Redact(flat); n != 1 || safe["password"] != Mask {
		t.Errorf("password from attributes_flat must be masked: %v", safe)
	}
}
