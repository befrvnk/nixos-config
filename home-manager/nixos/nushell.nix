# NixOS-specific runtime reader and aliases; shared integrations remain unchanged.
_: {
  programs.nushell = {
    extraConfig = ''
      # Pipeline aliases are invalid nushell (only command calls can be aliased).
      def firewall-log [] { journalctl -k | grep 'refused' }
      def firewall-log-live [] { sudo dmesg --follow | grep 'refused' }
    ''
    + builtins.readFile ./noctalia/nushell-theme.nu;
  };
}
