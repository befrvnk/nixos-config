{ inputs }:
let
  sharedOverlays = [
    inputs.claude-code.overlays.default
    (import ../overlays/cliamp.nix { cliampSrc = inputs.cliamp; })
    (import ../overlays/gh-enhance.nix)
    (import ../overlays/kleinanzeigen.nix)
    (import ../overlays/kotlin-lsp.nix)
    (import ../overlays/pi-bolt.nix)
    (import ../overlays/pi-coding-agent.nix)
    (import ../overlays/runtime-tools.nix)
    (import ../overlays/user-scanner.nix)

    # Extra packages from flakes
    (final: _prev: {
      worktrunk = final.callPackage ../pkgs/worktrunk/package.nix {
        worktrunkSrc = inputs.worktrunk;
      };
    })
  ];

  nixosOverlays = sharedOverlays ++ [
    inputs.android-nixpkgs.overlays.default
    (import ../overlays/android-studio-canary.nix { nixpkgsSrc = inputs.nixpkgs; })
    (import ../overlays/claude-code.nix)
    (import ../overlays/domain-check.nix)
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
    # nix-darwin's current manual builder still passes removed *-toc-depth
    # flags, but nixos-render-docs in nixpkgs unstable now requires --sidebar-depth.
    # Keep the generated Darwin manual buildable until nix-darwin updates.
    (_final: prev: {
      nixos-render-docs = prev.writeShellScriptBin "nixos-render-docs" ''
        set -euo pipefail

        args=()
        while [ "$#" -gt 0 ]; do
          case "$1" in
            --toc-depth | --chunk-toc-depth | --section-toc-depth)
              args+=(--sidebar-depth)
              shift
              if [ "$#" -gt 0 ] && [ "''${1#-}" = "$1" ]; then
                args+=("$1")
                shift
              else
                args+=(1)
              fi
              ;;
            --toc-depth=* | --chunk-toc-depth=* | --section-toc-depth=*)
              args+=("--sidebar-depth=''${1#*=}")
              shift
              ;;
            *)
              args+=("$1")
              shift
              ;;
          esac
        done

        exec ${prev.lib.getExe prev.nixos-render-docs} "''${args[@]}"
      '';
    })
    # direnv: fix Darwin build issues until nixpkgs catches up
    # - CGO is required for -linkmode=external on Darwin
    # - checkPhase currently hangs/fails in shell integration tests on Darwin
    (_final: prev: {
      direnv = prev.direnv.overrideAttrs (old: {
        env = (old.env or { }) // {
          CGO_ENABLED = "1";
        };
        doCheck = false;
      });
    })
    # Nushell 0.112.1 currently fails Darwin sandboxed SHLVL tests with
    # "Operation not permitted"; keep the package buildable until upstream/nixpkgs catches up.
    (_final: prev: {
      nushell = prev.nushell.overrideAttrs {
        doCheck = false;
      };
    })
    # Desktop AI agent apps
    (import ../overlays/google-antigravity.nix)
    (import ../overlays/openchamber.nix)
    (import ../overlays/supacode.nix)
  ];
in
{
  inherit darwinOverlays nixosOverlays;
}
