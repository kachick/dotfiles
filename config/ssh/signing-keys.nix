# Public keys trusted by local `git verify-commit` / `git log --show-signature`.
# Keep retired signing keys listed so older commits still verify locally.
# GitHub also keeps past commits Verified after key rotation or removal:
#   - https://blog.github.com/changelog/2024-11-12-persistent-commit-signature-verification-now-in-public-preview/
#   - https://github.com/kachick/times_kachick/issues/252
[
  # scarab
  "ecdsa-sha2-nistp384 AAAAE2VjZHNhLXNoYTItbmlzdHAzODQAAAAIbmlzdHAzODQAAABhBCSKMlNiMWgd6YhL+XUyuKcHovAAG4gZQ91Ae2JbN83cKWlNjr3O+Rs0dPimzKQuZWLQqwHW0ZJXhMEQ+Z05OVWXbCIQLK4tvCo3wEkBkFD51Fcpxn5lep30vhZjk310NA=="

  # mantis
  "ecdsa-sha2-nistp384 AAAAE2VjZHNhLXNoYTItbmlzdHAzODQAAAAIbmlzdHAzODQAAABhBBOry9XMnH888oEW6vufxO1tSdhaEyAcGrsD919juIDdCSImcnS+KyxbRwfj/1RlQsFGaZ1BpJBzXX1v6CS3bjAX+E0LOLsRO6BJj3U5Tq4Ituk88aqexcicftjdCsyVkg=="

  # algae
  "ecdsa-sha2-nistp384 AAAAE2VjZHNhLXNoYTItbmlzdHAzODQAAAAIbmlzdHAzODQAAABhBMP/AIKt/+vQNohlbbUXTQuLQX089VoSy3ABOIBMJU27FVYLpgj39ucL8SeYNo/91ShQRn0G9B1PP5YI30bPh3OixsMRiCZpRRe7e9oZnFIaaqmhyvBwQzSk96vsGv8TQg=="

  # moss
  "ecdsa-sha2-nistp384 AAAAE2VjZHNhLXNoYTItbmlzdHAzODQAAAAIbmlzdHAzODQAAABhBOb1hpFfqKkgU4/lWceo4IKxux9Y98YnV17hjYu1PHTxkOvN1vZfYtb6Fq9AWCOf+uM5Yvk5joRH5AjEuRgIFt92JcrXr9IIM0+pau05L//04AMmFCAoJj76QgH5BkafkQ=="
]
