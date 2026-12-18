{
  pkgs,
  go_1_27,
  ...
}:
pkgs.writeShellApplication rec {
  name = "bump_gomod";
  text = builtins.readFile ./${name}.bash;
  runtimeInputs =
    (with pkgs; [
      gitMinimal
      gnugrep
      findutils # `xargs`
    ])
    ++ [
      go_1_27
    ];
  meta = {
    description = "Update go.mod with method of https://github.com/kachick/times_kachick/issues/265";
  };
}
