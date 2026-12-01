{ lib, ... }:

{
  programs.zoxide = {
    enable = true;
    enableBashIntegration = true;
    enableNushellIntegration = true;
  };

  # zoxide's generated `export alias z = __zoxide_z` makes nushell's status
  # line render the internal target (`__zoxide_z ...(rest)`) while typing.
  # Real defs shadow the aliases and keep the display on `z`/`zi`.
  programs.nushell.extraConfig = lib.mkOrder 2100 ''
    def --env --wrapped z [...rest: directory] { __zoxide_z ...$rest }
    def --env --wrapped zi [...rest: string] { __zoxide_zi ...$rest }
  '';
}
