# <resource_kind>/<resource_id>/<role>/<member_type>/<member_id>
tofu import cloudipam_iam_member.example stage/00000000-0000-0000-0000-000000000000/roles/ipam.allocator/serviceAccount/11111111-1111-1111-1111-111111111111

# the root has no id
tofu import cloudipam_iam_member.example root/roles/ipam.viewer/group/11111111-1111-1111-1111-111111111111
