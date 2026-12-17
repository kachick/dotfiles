# Setup to develop NixOS/nixpkgs

Personal setups, I should ensure these files are still ignored in .gitignore.\
Nixpkgs is globally used and I should setup personal tools if I need.

## Note

If I can simply sync the devcontainer setup.

```bash
echo 'use flake' >.envrc
mkdir -p .vscode
nu --stdin --commands 'from json | to json' <.devcontainer/devcontainer.json | jq '.customizations.vscode.settings' >.vscode/settings.json
```
