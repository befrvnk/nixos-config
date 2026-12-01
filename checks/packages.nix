{ lib, pkgs, ... }:
{
  home-cleanup = pkgs.callPackage ../pkgs/home-cleanup/package.nix { };

  pi-extension-tests = pkgs.runCommand "pi-extension-tests" { } ''
    test_files="$(${pkgs.findutils}/bin/find ${../home-manager/shared/pi/extensions} \( -name '*.test.ts' -o -name '*.test.mjs' \) | ${pkgs.coreutils}/bin/sort | ${pkgs.gnused}/bin/sed ':a;N;$!ba;s/\n/ /g')"
    ${pkgs.tsx}/bin/tsx --test --test-concurrency=1 $test_files
    touch $out
  '';

  pi-package-smoke = pkgs.runCommand "pi-package-smoke" { } ''
    PI_BIN=${pkgs.pi-coding-agent}/bin/pi \
      ${pkgs.bash}/bin/bash ${../scripts/smoke-test-pi-package.sh} ${../home-manager/shared/pi}
    touch $out
  '';

  # Building this derivation runs `go test`, which checks the Go ports
  # against the golden files captured from the Python implementations.
  runtime-tools = pkgs.callPackage ../pkgs/runtime-tools/package.nix { };

  # Live oracle for the theme-output preparer while both implementations
  # exist: replays identical scenario trees through the Python script and
  # the Go binary and diffs stdout, exit codes and the resulting trees.
  # Removed together with the .py once the Go binary is confirmed live.
  runtime-tools-prepare-conformance =
    let
      script = ../home-manager/nixos/noctalia/prepare_theme_output.py;
      goTools = pkgs.callPackage ../pkgs/runtime-tools/package.nix { };
    in
    pkgs.runCommand "runtime-tools-prepare-conformance"
      {
        nativeBuildInputs = [
          pkgs.coreutils
          pkgs.diffutils
          pkgs.findutils
          pkgs.gnused
          pkgs.python3
        ];
      }
      ''
        printf '#!/bin/sh\nexec ${pkgs.python3}/bin/python3 ${script} "$@"\n' > py-wrapper
        printf '#!/bin/sh\nexec ${goTools}/bin/prepare-theme-output "$@"\n' > go-wrapper
        chmod +x py-wrapper go-wrapper

        run_scenarios() {
          bin="$1"
          root="$2"
          report="$3"
          mkdir -p "$root/config"

          record() {
            # Guarded assignment: the builder runs under set -e and a
            # deliberately failing scenario must not kill the harness.
            # captured: never named out, which holds the store path.
            code=0
            captured=$("$bin" "$@" 2>/dev/null) || code=$?
            printf '%s\n' "$captured" | sed "s|$root|<ROOT>|g" >> "$report"
            echo "exit=$code" >> "$report"
          }

          cat > "$root/manifest.json" <<EOF
        [
          {"theme": "$root/config/app/theme.toml", "backup": "$root/state/app.pre-template", "placeholder": "# seeded app"},
          {"theme": "$root/config/ghostty/theme", "backup": "$root/state/ghostty.pre-template", "placeholder": null}
        ]
        EOF

          # Fresh manifest: explicit and default placeholders in one process.
          record --manifest "$root/manifest.json"
          # Private writable output is skipped; rerun is idempotent.
          printf 'runtime colors\n' > "$root/config/app/theme.toml"
          record --manifest "$root/manifest.json"

          # A symlinked output is backed up and detached, target untouched.
          printf 'original-contents' > "$root/target"
          ln -s "$root/target" "$root/config/linked-theme"
          record "$root/config/linked-theme" "$root/state/linked.pre" --placeholder "# seed"

          # A read-only output is backed up and made writable.
          printf 'read-only contents' > "$root/config/readonly-theme"
          chmod 0444 "$root/config/readonly-theme"
          record "$root/config/readonly-theme" "$root/state/readonly.pre"

          # A hardlinked output is backed up and detached.
          printf 'shared contents' > "$root/source"
          ln "$root/source" "$root/config/hardlinked-theme"
          record "$root/config/hardlinked-theme" "$root/state/hardlinked.pre"

          # An existing backup is preserved as-is.
          mkdir -p -m 0700 "$root/state"
          printf 'first-backup' > "$root/state/preserved.pre"
          printf 'later contents' > "$root/config/backup-theme"
          chmod 0444 "$root/config/backup-theme"
          record "$root/config/backup-theme" "$root/state/preserved.pre"

          # A parent resolving into the store is rejected without writing.
          ln -s /nix/store/nonexistent-conformance "$root/store-link"
          record "$root/store-link/theme" "$root/state/store.pre"

          # No arguments is a usage error.
          record

          (cd "$root" && find . -name manifest.json -prune -o -printf '%P %m %y\n' | sort >> "$report")
          (cd "$root" && find . -type f ! -name manifest.json -print0 | sort -z | xargs -0 sha256sum >> "$report")
          (cd "$root" && find . -type l -printf '%P -> %l\n' | sort >> "$report")
        }

        # Absolute roots keep scenario symlinks resolvable from any cwd.
        run_scenarios ./py-wrapper "$PWD/py-root" py.report
        run_scenarios ./go-wrapper "$PWD/go-root" go.report
        diff -u py.report go.report
        touch $out
      '';

  inherit (pkgs)
    cliamp
    gh-enhance
    kleinanzeigen
    kotlin-lsp
    pi-coding-agent
    user-scanner
    ;
}
// lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
  inherit (pkgs)
    domain-check
    idea-community
    ;
}
