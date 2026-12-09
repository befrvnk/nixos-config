{ inputs, ... }:

{
  imports = [ inputs.luciole.homeModules.default ];

  # Leave settings alone: GUI choices stay writable in settings.toml.
  programs.luciole.enable = true;
}
