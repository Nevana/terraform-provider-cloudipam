# Import by the UUID the server assigned. With Terraform, run terraform instead of tofu.
tofu import cloudipam_block.example 00000000-0000-0000-0000-000000000000

# Or by name path.
tofu import cloudipam_block.example acme/main
