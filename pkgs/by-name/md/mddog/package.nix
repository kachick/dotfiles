{
  lib,
  fetchFromGitHub,
  dejavu_fonts,
  makeFontsConf,
  makeWrapper,
  nix-update-script,
  noto-fonts,
  noto-fonts-color-emoji,
  rustPlatform,
  stdenv,
  stix-two,
  versionCheckHook,
}:

let
  fontsConf = makeFontsConf {
    fontDirectories = [
      dejavu_fonts
      noto-fonts
      noto-fonts-color-emoji
      stix-two
    ];
  };
in
rustPlatform.buildRustPackage (finalAttrs: {
  pname = "mddog";
  version = "2.2.0";

  src = fetchFromGitHub {
    owner = "qu8n";
    repo = "mddog";
    tag = "v${finalAttrs.version}";
    hash = "sha256-hnXOpmgynnUYdChIhiBj+JnvAsFQpapuJGJQemgyE8I=";
  };

  __structuredAttrs = true;

  cargoHash = "sha256-BlO/W3mp7vNbKEbB7dq/ePfn5vS40UQxMMtowEYw6X0=";

  # Ctrl-Shift-c arrives as kitty mod 5 (Ctrl+Shift), which upstream folds
  # into Ctrl-c (Quit). Map it to Copy while keeping plain Ctrl-c as Quit.
  postPatch = ''
    substituteInPlace src/term/mod.rs \
      --replace-fail "(8, 'c') => Some(Key::Copy)," "(5, 'c' | 'C') | (8, 'c') => Some(Key::Copy),"
  '';

  nativeBuildInputs = lib.optionals stdenv.hostPlatform.isLinux [ makeWrapper ];

  # Upstream Linux builds need fontconfig to find text, emoji, and math fonts at runtime.
  postInstall = lib.optionalString stdenv.hostPlatform.isLinux ''
    wrapProgram $out/bin/mdd --set-default FONTCONFIG_FILE ${fontsConf}
  '';

  # Upstream check suite runs PTY and visual golden tests tied to specific host fonts and terminals.
  doCheck = false;

  doInstallCheck = true;
  nativeInstallCheckInputs = [ versionCheckHook ];
  versionCheckProgramArg = "--version";

  passthru.updateScript = nix-update-script {
    extraArgs = [
      # nix-update does not pass --flake to child scripts: https://github.com/Mic92/nix-update/pull/330
      "--flake"
    ];
  };

  meta = {
    description = "Read Markdown in your terminal like it's on GitHub or Obsidian, with big headings, diagrams, and math";
    homepage = "https://github.com/qu8n/mddog";
    license = lib.licenses.mit;
    mainProgram = "mdd";
    platforms = lib.platforms.unix;
  };
})
