package importer

import (
	"strings"
	"testing"

	"tf-importium/internal/analyze"
	"tf-importium/internal/model"
)

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"tfer--vpc-0aaa1111": "vpc_0aaa1111", "tfer--123": "r_123", "tfer--Z123ABC": "z123abc", "plain": "plain",
	} {
		if got := analyze.CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRewriteRenamesHeaderAndReferences(t *testing.T) {
	vpc := &model.Resource{Type: "aws_vpc", Name: "tfer--vpc-1", TFName: "vpc_1"}
	sub := &model.Resource{Type: "aws_subnet", Name: "tfer--subnet-1", TFName: "subnet_1"}
	cl := &model.Checklist{Resources: []model.Resource{*vpc, *sub}}
	block := "resource \"aws_subnet\" \"tfer--subnet-1\" {\n  vpc_id = \"${aws_vpc.tfer--vpc-1.id}\"\n  other  = aws_vpc.tfer--vpc-1.id\n}\n"
	out := rewrite(block, sub, renameRules(cl))
	for _, want := range []string{`"subnet_1"`, "aws_vpc.vpc_1.id}", "other  = aws_vpc.vpc_1.id"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "tfer--") {
		t.Errorf("old names left behind:\n%s", out)
	}
}

func TestRemoteStateReferencesBecomeDirect(t *testing.T) {
	vpc := model.Resource{Type: "aws_vpc", Name: "tfer--vpc-0abc", TFName: "vpc_0abc"}
	cl := &model.Checklist{Resources: []model.Resource{vpc}}
	in := `vpc_id = "${data.terraform_remote_state.vpc.outputs.aws_vpc_tfer--vpc-0abc_id}"`
	out := rewriteRemote(in, cl)
	if out != `vpc_id = "${aws_vpc.vpc_0abc.id}"` {
		t.Errorf("got %s", out)
	}
	unknown := `x = "${data.terraform_remote_state.vpc.outputs.aws_vpc_tfer--gone_id}"`
	if rewriteRemote(unknown, cl) != unknown {
		t.Error("unknown references must be left alone so the plan reports them")
	}
}
