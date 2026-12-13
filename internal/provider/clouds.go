package provider

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

// ---- AWS -------------------------------------------------------------

type AWS struct{}

func (AWS) Name() string       { return "aws" }
func (AWS) Label() string      { return "Amazon Web Services" }
func (AWS) Engine() string     { return "terraformer" }
func (AWS) Binaries() []string { return []string{"terraformer", "terraform", "aws"} }
func (AWS) Fields() []Field {
	return []Field{
		{Key: "profile", Label: "AWS profile", Default: os.Getenv("AWS_PROFILE"), Placeholder: "default"},
		{Key: "region", Label: "Region(s), comma separated", Default: firstNonEmpty(os.Getenv("AWS_REGION"), os.Getenv("AWS_DEFAULT_REGION"), "us-east-1"), Required: true},
		{Key: "resources", Label: "Resource types (blank = recommended set)", Placeholder: strings.Join(AWS{}.DefaultResources(), ",")},
	}
}
func (AWS) DefaultResources() []string {
	return []string{"vpc", "subnet", "igw", "nat", "route_table", "sg", "iam", "kms", "s3", "rds", "dynamodb", "ec2_instance", "elb", "alb", "eks", "lambda", "sqs", "sns", "route53", "acm", "cloudwatch"}
}
func (AWS) PluginConstraint() string            { return "~> 5.0" }
func (GCP) PluginConstraint() string            { return "~> 5.0" }
func (Azure) PluginConstraint() string          { return "" }
func (AWS) TerraformProvider() (string, string) { return "registry.terraform.io/hashicorp/aws", "aws" }
func (AWS) Identity(ctx context.Context, s map[string]string) (string, error) {
	args := []string{"sts", "get-caller-identity", "--output", "json"}
	if p := s["profile"]; p != "" {
		args = append(args, "--profile", p)
	}
	out, err := run(ctx, nil, "aws", args...)
	if err != nil {
		return "", err
	}
	return jsonString(out, "Arn"), nil
}
func (a AWS) DiscoverArgs(s map[string]string, outDir string) (string, []string, error) {
	res := csv(s["resources"])
	if len(res) == 0 {
		res = a.DefaultResources()
	}
	args := []string{"import", "aws", "--resources=" + strings.Join(res, ","), "--regions=" + s["region"],
		"--path-output=" + outDir, "--path-pattern={output}/{service}/", "--compact=true"}
	if p := s["profile"]; p != "" {
		args = append(args, "--profile="+p)
	}
	return "terraformer", args, nil
}
func (AWS) ListArgs(map[string]string) (string, []string) {
	return "terraformer", []string{"import", "aws", "list"}
}

// ---- GCP -------------------------------------------------------------

type GCP struct{}

func (GCP) Name() string       { return "gcp" }
func (GCP) Label() string      { return "Google Cloud" }
func (GCP) Engine() string     { return "terraformer" }
func (GCP) Binaries() []string { return []string{"terraformer", "terraform", "gcloud"} }
func (GCP) Fields() []Field {
	return []Field{
		{Key: "project", Label: "GCP project id", Required: true, Default: os.Getenv("GOOGLE_CLOUD_PROJECT")},
		{Key: "region", Label: "Region(s), comma separated", Default: "us-central1", Required: true},
		{Key: "resources", Label: "Resource types (blank = recommended set)", Placeholder: strings.Join(GCP{}.DefaultResources(), ",")},
	}
}
func (GCP) DefaultResources() []string {
	return []string{"networks", "subnetworks", "firewall", "routes", "addresses", "iam", "kms", "gcs", "cloudsql", "instances", "disks", "gke", "forwardingRules", "dns", "pubsub", "cloudFunctions"}
}
func (GCP) TerraformProvider() (string, string) {
	return "registry.terraform.io/hashicorp/google", "google"
}
func (GCP) Identity(ctx context.Context, s map[string]string) (string, error) {
	out, err := run(ctx, nil, "gcloud", "auth", "list", "--filter=status:ACTIVE", "--format=json")
	if err != nil {
		return "", err
	}
	var accts []struct {
		Account string `json:"account"`
	}
	if json.Unmarshal(out, &accts) != nil || len(accts) == 0 {
		return "", errors.New("no active gcloud account (run: gcloud auth login)")
	}
	return accts[0].Account + " @ " + s["project"], nil
}
func (g GCP) DiscoverArgs(s map[string]string, outDir string) (string, []string, error) {
	if s["project"] == "" {
		return "", nil, errors.New("gcp needs --project")
	}
	res := csv(s["resources"])
	if len(res) == 0 {
		res = g.DefaultResources()
	}
	return "terraformer", []string{"import", "google", "--resources=" + strings.Join(res, ","),
		"--projects=" + s["project"], "--regions=" + s["region"],
		"--path-output=" + outDir, "--path-pattern={output}/{service}/", "--compact=true"}, nil
}
func (GCP) ListArgs(map[string]string) (string, []string) {
	return "terraformer", []string{"import", "google", "list"}
}

// ---- Azure -----------------------------------------------------------

type Azure struct{}

func (Azure) Name() string       { return "azure" }
func (Azure) Label() string      { return "Microsoft Azure" }
func (Azure) Engine() string     { return "aztfexport" }
func (Azure) Binaries() []string { return []string{"aztfexport", "terraform", "az"} }
func (Azure) Fields() []Field {
	return []Field{
		{Key: "resource_group", Label: "Resource group to export", Required: true},
	}
}
func (Azure) DefaultResources() []string { return nil }
func (Azure) TerraformProvider() (string, string) {
	return "registry.terraform.io/hashicorp/azurerm", "azurerm"
}

// Identity only reads the current az context. It never runs `az account set`.
func (Azure) Identity(ctx context.Context, s map[string]string) (string, error) {
	out, err := run(ctx, nil, "az", "account", "show", "-o", "json")
	if err != nil {
		return "", err
	}
	var a struct {
		Name     string `json:"name"`
		ID       string `json:"id"`
		TenantID string `json:"tenantId"`
		User     struct {
			Name string `json:"name"`
		} `json:"user"`
	}
	if err := json.Unmarshal(out, &a); err != nil {
		return "", err
	}
	return a.User.Name + " @ " + a.Name + " (tenant " + a.TenantID + ")", nil
}
func (Azure) DiscoverArgs(s map[string]string, outDir string) (string, []string, error) {
	if s["resource_group"] == "" {
		return "", nil, errors.New("azure needs --resource-group")
	}
	return "aztfexport", []string{"resource-group", "--non-interactive", "--overwrite",
		"--output-dir", outDir, "--provider-name", "azurerm", s["resource_group"]}, nil
}
func (Azure) ListArgs(map[string]string) (string, []string) { return "", nil }

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
