# terraform-provider-cloud-ipam

Terraform and OpenTofu provider for [cloud-ipam](https://github.com/Nevana/cloudIPAM).

```hcl
provider "cloudipam" {
  url   = "https://ipam.example.com" # or CLOUD_IPAM_URL
  token = var.ipam_token             # or CLOUD_IPAM_TOKEN, an ipam_t_… API token
}
```

## Resources

| Resource | API |
| --- | --- |
| `cloudipam_org` | `/v1/orgs` |
| `cloudipam_block` | `/v1/orgs/{id}/blocks` |
| `cloudipam_stage` | `/v1/blocks/{id}/stages` |
| `cloudipam_subnetwork` | `/v1/stages/{id}/subnetworks` |
| `cloudipam_secondary_range` | `/v1/subnetworks/{id}/secondary-ranges` |

Data sources: `cloudipam_next_available` (`block_id` or `stage_id`, `prefix_length`,
optional `candidate_count`) and `cloudipam_lookup` (`q`; `matches` holds the deepest node of each match).

- Stages and subnetworks take `cidr` or `prefix_length` (not both). With `prefix_length` the server picks a
  free prefix and `cidr` holds it. Changing either replaces the resource.
- Every update and delete sends `If-Match` with the stored `revision`. A `412` fails with
  "changed outside Terraform, run a refresh".
- Orgs, blocks and stages offer `recursive_delete` (off by default).
- Blocks follow the server's `protect_new_blocks` setting: set `deletion_protection = false` to destroy one.
- Import by id: `terraform import cloudipam_subnetwork.app <uuid>`. `prefix_length` and `recursive_delete`
  are not stored by the server and stay empty after an import.

See `examples/subnet`.

## Development

```sh
go test ./...                                   # unit tests
TF_ACC=1 CLOUD_IPAM_URL=… CLOUD_IPAM_TOKEN=… go test ./...   # against a running cloud-ipam
```
