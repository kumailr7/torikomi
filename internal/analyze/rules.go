package analyze

import (
	"regexp"

	"tf-importium/internal/model"
)

type rule struct {
	re       *regexp.Regexp
	category string
	risk     model.Risk
	reason   string
	disp     model.Disposition
}

func r(pat, cat string, risk model.Risk, reason string) rule {
	return rule{re: regexp.MustCompile(pat), category: cat, risk: risk, reason: reason, disp: model.Import}
}

func skip(pat, cat, reason string) rule {
	x := r(pat, cat, model.RiskLow, reason)
	x.disp = model.Skip
	return x
}

// Category waves: foundation and network first, then identity, data, compute, edge.
var categoryWave = map[string]int{
	"foundation": 0, "network": 0, "identity": 1, "data": 2, "compute": 3, "other": 3, "edge": 4,
}

const (
	lo  = model.RiskLow
	med = model.RiskMedium
	hi  = model.RiskHigh
)

// First match wins, so specific rules sit above general ones.
var rules = []rule{
	// provider-created defaults: normally not worth owning in Terraform
	skip(`^aws_default_`, "network", "Created by AWS for every account or VPC; importing it rarely helps."),
	skip(`^aws_iam_service_linked_role$`, "identity", "AWS-managed role; AWS recreates it on demand."),

	// ---- AWS
	r(`^aws_kms_`, "identity", hi, "KMS keys protect data; a replace or deletion can make data unreadable."),
	r(`^aws_iam_`, "identity", med, "IAM drift can widen or cut off access."),
	r(`^aws_(vpc|subnet|internet_gateway|nat_gateway|route_table|route|route_table_association|eip|vpc_endpoint|network_acl|network_acl_rule|vpc_dhcp_options|vpc_peering_connection|main_route_table_association)$`, "network", lo, ""),
	r(`^aws_(security_group|security_group_rule|vpc_security_group_.*)$`, "network", med, "Rule changes can silently cut or open traffic."),
	r(`^aws_(db_|rds_|dynamodb_|efs_|elasticache_|elasticsearch_|opensearch_|redshift_|docdb_|neptune_|msk_|backup_|ebs_volume)`, "data", hi, "Stateful data store; a replace means data loss."),
	r(`^aws_s3_bucket$`, "data", hi, "Bucket holds data; a replace deletes or orphans it."),
	r(`^aws_s3_`, "data", med, "Bucket configuration; check against the live bucket."),
	r(`^aws_eks_cluster$`, "compute", hi, "A cluster replace rebuilds every workload on it."),
	r(`^aws_(instance|launch_template|autoscaling_group|launch_configuration|eks_|ecs_|lambda_|ecr_)`, "compute", med, ""),
	r(`^aws_(sqs_|sns_)`, "compute", med, "Queues can hold in-flight messages."),
	r(`^aws_cloudwatch_`, "compute", lo, ""),
	r(`^aws_route53_zone$`, "edge", hi, "DNS zone; a replace changes name servers and can cause an outage."),
	r(`^aws_(route53_|lb|alb|elb|acm_|cloudfront_|api_gateway|apigatewayv2_)`, "edge", med, "Customer-facing traffic path."),

	// ---- GCP
	r(`^google_kms_`, "identity", hi, "KMS keys protect data; a replace or deletion can make data unreadable."),
	r(`^google_(project_iam|service_account|iam_|project_service|organization_iam|folder_iam)`, "identity", med, "IAM drift can widen or cut off access."),
	r(`^google_compute_(network|subnetwork|route|router|router_nat|address|global_address|vpn_.*)$`, "network", lo, ""),
	r(`^google_compute_firewall$`, "network", med, "Rule changes can silently cut or open traffic."),
	r(`^google_(sql_|spanner_|bigtable_|bigquery_|filestore_|redis_|firestore_|compute_disk)`, "data", hi, "Stateful data store; a replace means data loss."),
	r(`^google_storage_bucket$`, "data", hi, "Bucket holds data; a replace deletes or orphans it."),
	r(`^google_storage_`, "data", med, "Bucket configuration; check against the live bucket."),
	r(`^google_container_`, "compute", hi, "A cluster or node pool replace disrupts every workload on it."),
	r(`^google_(compute_instance|compute_instance_group|compute_instance_template|cloudfunctions|cloudfunctions2|cloud_run|pubsub_)`, "compute", med, ""),
	r(`^google_dns_managed_zone$`, "edge", hi, "DNS zone; a replace changes name servers and can cause an outage."),
	r(`^google_(dns_|compute_(forwarding_rule|global_forwarding_rule|backend_service|url_map|target_.*|ssl_certificate|managed_ssl_certificate|health_check))`, "edge", med, "Customer-facing traffic path."),

	// ---- Azure
	r(`^azurerm_resource_group$`, "foundation", lo, ""),
	r(`^azurerm_key_vault`, "identity", hi, "Vault holds secrets and keys; deletion can be unrecoverable."),
	r(`^azurerm_(role_assignment|role_definition|user_assigned_identity)`, "identity", med, "RBAC drift can widen or cut off access."),
	r(`^azurerm_(virtual_network|subnet|route_table|route|public_ip|nat_gateway|network_interface|private_endpoint|subnet_.*)$`, "network", lo, ""),
	r(`^azurerm_network_security_(group|rule)$`, "network", med, "Rule changes can silently cut or open traffic."),
	r(`^azurerm_(mssql|sql_|postgresql|mysql|mariadb|cosmosdb|storage_account$|redis|managed_disk|data_lake)`, "data", hi, "Stateful data store; a replace means data loss."),
	r(`^azurerm_storage_`, "data", med, "Storage configuration; check against the live account."),
	r(`^azurerm_kubernetes_cluster`, "compute", hi, "A cluster replace disrupts every workload on it."),
	r(`^azurerm_(linux_|windows_|virtual_machine|app_service|function_app|container_|service_plan|orchestrated_)`, "compute", med, ""),
	r(`^azurerm_(dns_zone|private_dns_zone)$`, "edge", hi, "DNS zone; a replace changes name servers and can cause an outage."),
	r(`^azurerm_(dns_|private_dns_|lb|application_gateway|frontdoor|cdn_|firewall)`, "edge", med, "Customer-facing traffic path."),
}

func classify(typ string) (rule, bool) {
	for _, x := range rules {
		if x.re.MatchString(typ) {
			return x, true
		}
	}
	return rule{category: "other", risk: med, disp: model.Review,
		reason: "No rule for this resource type yet; treat it as unknown and review it by hand."}, false
}
