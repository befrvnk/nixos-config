{ inputs }:
let
  sharedOverlays = [
    inputs.claude-code.overlays.default
    # nixpkgs bumped nixComponents_git to libgit2_2 (2.0.0), breaking devenv 2.4.0's
    # pinned cachix/nix 2.35 fork (which expects libgit2 1.x). Drop once nixpkgs'
    # devenv package uses nixComponents_2_35 or updates its Nix fork for libgit2 2.
    (_final: prev: {
      devenv = prev.devenv.override {
        nixVersions = prev.nixVersions // {
          nixComponents_git = prev.nixVersions.nixComponents_git.overrideScope (
            _: _: {
              inherit (prev) libgit2;
            }
          );
        };
      };
    })
    (import ../overlays/google-antigravity.nix)
    (import ../overlays/kleinanzeigen.nix)
    (import ../overlays/kotlin-lsp.nix)
    (import ../overlays/pi-bolt.nix)
    (import ../overlays/runtime-tools.nix)
  ];

  nixosOverlays = sharedOverlays ++ [
    inputs.android-nixpkgs.overlays.default
    (import ../overlays/android-studio-canary.nix { nixpkgsSrc = inputs.nixpkgs; })
    (import ../overlays/claude-code.nix)
    # The pulse plugin's libpulse.so.0 / libpulse-simple.so.0 deps are missing
    # from nixpkgs' buildInputs; autoPatchelf fails the build without them.
    (_final: prev: {
      github-copilot-app = prev.github-copilot-app.overrideAttrs (old: {
        buildInputs = (old.buildInputs or [ ]) ++ [ prev.libpulseaudio ];
      });
    })
    (import ../overlays/idea-community.nix)
    (import ../overlays/openchamber.nix)
    (import ../overlays/profile-sync-daemon.nix)
    (import ../overlays/t3code.nix)
    # Umbriel and its portal move together: the compositor's portal protocol
    # surface must match the backend. Both come from the same upstream pin
    # (and cache) rather than nixpkgs' older copy; keep nixpkgs' NixOS module
    # and the trial launcher, which only consume pkgs.umbriel.
    (final: _prev: {
      umbriel = inputs.umbriel.packages.${final.stdenv.hostPlatform.system}.default;
      xdg-desktop-portal-umbriel =
        inputs.umbriel.packages.${final.stdenv.hostPlatform.system}.xdg-desktop-portal-umbriel;
    })
  ];

  darwinOverlays = sharedOverlays ++ [
    # Desktop AI agent apps
    (import ../overlays/openchamber.nix)
  ];
in
{
  inherit darwinOverlays nixosOverlays;
}
