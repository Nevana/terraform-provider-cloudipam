---
page_title: "Importing an existing hierarchy"
---

# Importing an existing hierarchy

Objects created in the UI or by another tool can be adopted without re-creating them. Write the configuration with the
current `cidr` (not `prefix_length`), then import each object by its id:

```terraform
# The tree already exists. Describe it, then import each object (see the guide).
resource "cloudipam_org" "acme" {
  name        = "acme"
  hyperscaler = "aws"
}

resource "cloudipam_block" "main" {
  org_id = cloudipam_org.acme.id
  name   = "main"
  cidr   = "10.0.0.0/8"
}

resource "cloudipam_stage" "prod" {
  block_id   = cloudipam_block.main.id
  stage_type = "prod"
  cidr       = "10.0.0.0/16"
}

resource "cloudipam_subnetwork" "app" {
  stage_id    = cloudipam_stage.prod.id
  name        = "app"
  subnet_type = "internal"
  cidr        = "10.0.0.0/24"
}
```

```sh
tofu import cloudipam_org.acme        <org id>
tofu import cloudipam_block.main      <block id>
tofu import cloudipam_stage.prod      <stage id>
tofu import cloudipam_subnetwork.app  <subnetwork id>
```

Terraform: use `terraform import` with the same arguments.

Instead of an id you can use the names, from the org down to the object: `acme/main/prod/app` for a subnetwork,
`acme/main/prod` for a stage, `acme` for an org. The provider resolves each name through the list endpoints and fails
when a name matches nothing or more than one object. Terraform 1.12 and newer also accept import blocks with a resource
identity (`identity = { id = "<id>" }`); the identity is the id.

Ids are the UUIDs shown in the UI and returned by the API. Catalog entries (`cloudipam_hyperscaler`,
`cloudipam_stage_type`, `cloudipam_subnet_type`) are imported by slug. After the last import `tofu plan` (Terraform: `terraform plan`) shows no
changes, except for stages and subnetworks configured with `prefix_length`: the server does not store it, so the plan
shows an in-place update that only records it in state (no request is sent and nothing is replaced). Use `cidr` in the
configuration to avoid even that. `recursive_delete` and `prefix_length` are provider-side settings the server does not store; they stay empty
after an import.

To only *use* objects another team manages, do not import them: read them with the `cloudipam_org`, `cloudipam_block`,
`cloudipam_stage` and `cloudipam_subnetwork` data sources (by `id`, or by `name` plus the parent id) and put your own
subnetworks under them.
