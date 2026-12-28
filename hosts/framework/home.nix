{
  inputs,
  hostConfig,
  ...
}:

{
  home-manager = {
    backupFileExtension = "hm-backup";
    useGlobalPkgs = true;
    useUserPackages = true;
    users.${hostConfig.primaryUser} = {
      imports = [
        ../../home-manager/nixos/frank.nix
        ../../home-manager/nixos/umbriel
      ];
    };
    sharedModules = [
      inputs.vicinae.homeManagerModules.default
    ];
    extraSpecialArgs = {
      inherit inputs hostConfig;
      # Upstream module stays in lockstep with the flake-provided compositor and
      # portal; importing from pkgs.umbriel.src would read a derivation output
      # during evaluation, which `nix flake check --no-build` forbids.
      umbrielHomeModule = inputs.umbriel.homeModules.default;
    };
  };
}
