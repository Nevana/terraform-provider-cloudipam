# Import by the UUID the server assigned.
terraform import cloudipam_secondary_range.example 00000000-0000-0000-0000-000000000000

# Or by name path.
terraform import cloudipam_secondary_range.example acme/main/prod/app/pods
