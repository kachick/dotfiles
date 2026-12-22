# Active public keys trusted by local `git verify-commit` / `git log --show-signature`.
# Drop retired keys on rotation so old keys are not trusted for new commits;
# GitHub keeps past commits Verified after key rotation or removal:
#   - https://blog.github.com/changelog/2024-11-12-persistent-commit-signature-verification-now-in-public-preview/
#   - https://github.com/kachick/times_kachick/issues/252
[
  # scarab
  "ecdsa-sha2-nistp384 AAAAE2VjZHNhLXNoYTItbmlzdHAzODQAAAAIbmlzdHAzODQAAABhBNFXVjP0Uc17amCdmJwckBvos+d5CsX0h8aiDbUWc3ps4PFzBcUTItktUqPrvTR9TlUht/JYFn+g8KMEjHudi3P1LMS1DVN5LTQxhJ7BPnA1VGJzbwiR124CETwcxGMdPA=="

  # mantis
  "ecdsa-sha2-nistp384 AAAAE2VjZHNhLXNoYTItbmlzdHAzODQAAAAIbmlzdHAzODQAAABhBKJXzDgi7eeBc6o1ceOmXrmOPZtBCGBN4aCtwatVLvnqq0mmniFex9dfofw9A7SNCWt/Wev4tSfjLLEnU7LX6erVPgJg8gA5nTNxTD5yBx3No+RSv8CIfqRPzgEmPQkt8Q=="
]
