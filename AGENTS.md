# dotfiles

- Write new scripts, helper CLIs, and non-trivial GitHub Actions `run:` logic in standard-library Go (`cmd/dot-task`, `cmd/ci-build`, or `pkgs/by-name/`) instead of adding `.bash` files or inline shell scripts, keeping `vendorHash = null`.
- Reserve shell scripts strictly for shell rc files, shell functions that change caller state, bootstrap scripts where Go cannot run, or trivial one-to-few-line glue commands.
- Use and define long options (`--foo`) only; avoid short options (`-f`) unless an external tool has no long form.
- Avoid adding new 256-bit ECC-only encryption or key exchange (X25519, P-256); require ML-KEM hybrids (`age-keygen -pq`, TLS 1.3 `X25519MLKEM768`) or 256-bit symmetric ciphers (see 2026-12 CISA/NSA/ONCD guidance and <https://words.filippo.io/nsa-advisory/>).
- Prefer ML-DSA hybrids (`ssh-mldsa44-ed25519`) for new signing or auth when supported; where external services lack PQC, do not default to Ed25519 or P-256—prefer HTTPS/OAuth or RSA >= 3072 / P-384+.
- Keep code, comments, and commits generic about personal hardware: omit exact device or security-key models and serial numbers, using neutral labels (see `config/ssh/signing-keys.nix`) or generic terms like "hardware token".
- Use `lib.mkDefault` only when another configuration actually overrides the option; for options meant for external host repos, add `# repocheck: allow-unused-mkdefault: <reason>` (`cmd/lint --all` enforces this).
- Run `task ci:dev` (or `task check`) before committing; plain `task lint` and pre-commit hooks skip Go tests (`cmd/ci-build` included), sandbox tests, `iets eval-jobs`, `zizmor`, `ghadiag`, and `rumdl`.
