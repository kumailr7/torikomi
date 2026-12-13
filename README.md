# Torikomi (取り込み)

> *torikomi*: Japanese for "taking in", the word for importing. Bring existing cloud infrastructure into Terraform, one verified step at a time.

[![CI](https://github.com/kumailr7/torikomi/actions/workflows/ci.yml/badge.svg)](https://github.com/kumailr7/torikomi/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Next.js](https://img.shields.io/badge/ui-Next.js%2015-000000?logo=nextdotjs)](https://nextjs.org/)
[![Terraform](https://img.shields.io/badge/terraform-import%20blocks-7B42BC?logo=terraform&logoColor=white)](https://developer.hashicorp.com/terraform/language/import)
[![Clouds](https://img.shields.io/badge/clouds-AWS%20%7C%20GCP%20%7C%20Azure-8A63F5)](#install-and-run)
[![Status](https://img.shields.io/badge/status-alpha-orange)](#status)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Bring existing cloud infrastructure under Terraform without guessing.
Connect a cloud, let the analyzer rank every resource by risk, review the
checklist and map, then import one verified step at a time.

## Flow

1. **Pick a cloud and connect** (`torikomi`): AWS, GCP or Azure. Identity is checked read-only.
2. **Discover**: terraformer (AWS, GCP) or aztfexport (Azure) writes config and state into a scratch workspace. Nothing touches the cloud or a real backend.
3. **Analyze**: deterministic rules assign risk, dependency order and complexity. An optional Claude agent (`--agent`) writes the plain-language summary from masked metadata only.
4. **Review**: local UI (`torikomi ui`) with checklist, risk table and a dependency map. `torikomi diagram` exports `.drawio`; `torikomi rover` shows a dry plan in rover.
5. **Dry plan** per step. **Green means exactly one thing**: `terraform plan` shows zero add, zero change, zero destroy.
6. **Import** (`torikomi run`): lifts the generated resource blocks into your real workspace with native `import {}` blocks, re-plans there, asks you to type `import N`, backs up state, then applies the saved plan.

## Safety rules, enforced in code

- Risk tiers and the green/red verdict are rules and plan parsing, never model output.
- Every high-risk resource (databases, buckets, KMS, DNS zones, clusters) is its own step.
- Secrets are masked before the UI, the checklist file or the agent see anything. Plan diffs report attribute names, never values.
- The UI binds to loopback, rejects foreign Host/Origin, and cannot apply an import.
- No import without a green plan, a typed confirmation and a state backup. Existing files are never overwritten; a blocked step removes what it added.
- The workspace (`.torikomi/`) holds raw state with secrets: mode 0700, self-gitignored.

## Install and run

```
go build -o torikomi ./cmd/torikomi
./torikomi doctor        # which tools are missing
./torikomi               # guided flow
./torikomi scan --provider aws --region us-east-1 --profile dev
./torikomi scan --provider aws --from-dir testdata/aws-sample   # try it without a cloud
```

Needs `terraform`, plus `terraformer` + `aws`/`gcloud`, or `aztfexport` + `az`.

## Fixing, renaming, undoing

- **Blocked step?** `torikomi fix --step N` shows which generated attributes differ from the live resource, edits the generated config in the scratch directory (scalars only, never secrets) and re-plans. Maps and lists need a manual edit.
- **Clean names:** imports rename `tfer--vpc-0abc` to `vpc_0abc` and rewrite references between resources. Because they are imported under the new name, no `moved {}` blocks are needed.
- **Already managed?** `scan --managed-dir DIR` skips resources already in that workspace's state, and `run` refuses to import one twice.
- **Undo:** each import records its state backup. `torikomi rollback --step N` (typed confirmation) restores it and removes the files the import added.

## Known limits

- Terraformer is archived by Google (last push March 2026). It is used for discovery and config generation only; the final write uses Terraform's own import, so the dependency is replaceable. The engine layer is in `internal/engine` and `internal/provider`.
- Azure uses resource-group scope and does not use `az account set`.
- Risk rules cover common AWS/GCP/Azure types; unknown types are flagged for manual review.
- UI is review-only by design. The map shows dependencies found by matching resource IDs.

## The web UI (Next.js)

Source is in `web/` (Next.js 15, React 19, TypeScript). The UI covers the whole flow: pick a cloud,
connect (read-only identity check), scan and analyze with a live log, then Overview, Checklist
(dry-plan and skip per step) and Map. Applying an import stays in the terminal.

```
make build                      # builds web/, embeds it, produces bin/torikomi (one binary)
bin/torikomi ui             # serves the UI on 127.0.0.1

# hot-reload development
TORIKOMI_DEV_ORIGIN=http://localhost:3000 bin/torikomi ui --no-open --port 47600
cd web && npm run dev           # http://localhost:3000, /api is proxied to the Go server
```

## Status

Alpha. Tested end to end (scan, dry plan, fix, import, verify, rollback) against [Floci](https://github.com/floci-io/floci),
a local AWS emulator, using real terraformer and the real AWS provider. Not yet validated against real AWS, GCP or Azure
accounts, and the Azure/aztfexport and GCP paths have no live test. Nested-block drift (for example a DynamoDB
`point_in_time_recovery` block) still needs a manual edit. Try it on a non-production account first.

Green allows only differences that exist purely in Terraform and never reach the cloud API (`revoke_rules_on_delete`,
`timeouts`, `force_destroy` and a few similar). They are listed as notes on the step; any other change blocks it.

## Development

```
make test     # go vet + go test ./...
make build    # builds the web UI and the single binary in bin/
```

## License

MIT, see [LICENSE](LICENSE).
