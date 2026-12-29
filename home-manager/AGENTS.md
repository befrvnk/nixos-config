# Home-Manager Configuration

User-level configurations organized by platform.

## Directory Structure

```
home-manager/
├── nixos/             # NixOS-specific modules
│   ├── frank.nix      # Main config (imports all NixOS modules)
│   ├── umbriel/       # Compositor session (Wayland)
│   ├── desktop-tools  # brightness/DDC, ABM, guarded-suspend helpers
│   ├── noctalia/      # Native Noctalia V5 shell (overview-only)
│   ├── appearance.nix # Shared fonts, fontconfig, and pointer cursor
│   └── */             # Other NixOS-specific configs
├── darwin/            # Darwin-specific modules
│   ├── frank.nix      # Main config (imports shared + darwin modules)
│   ├── ghostty.nix    # Terminal (Homebrew package)
│   ├── nushell.nix    # Shell (macOS overrides)
│   ├── packages.nix   # CLI packages
│   └── zen-browser.nix
├── shared/            # Cross-platform modules
│   ├── default.nix    # Shared import entry point
│   ├── nushell.nix    # Shell (shared config, keybindings, carapace)
│   ├── atuin.nix      # Shell history
│   ├── git.nix        # Version control
│   ├── starship.nix   # Prompt
│   ├── ssh.nix        # SSH config
│   └── */             # Other shared configs
└── mcp/               # MCP server configurations
    └── anytype.nix    # Anytype MCP server
```

## Platform Decision Criteria

**Shared module** (put in `shared/`):
- Pure CLI configuration
- No systemd services
- No Wayland/X11 dependencies
- No Noctalia runtime theme wiring

**NixOS-only** (put in `nixos/`):
- Uses systemd services
- Uses Wayland/compositor features
- Uses Noctalia runtime theming or `shared/appearance.nix`
- Desktop environment components

**Darwin-only** (put in `darwin/`):
- macOS-specific settings
- Homebrew-managed packages
- launchd services (rare)

## Adding New Modules

### Simple Module (single file)
1. Create `home-manager/<platform>/app.nix`
2. Import it from the platform entry point (`nixos/frank.nix` or `darwin/frank.nix`)
3. If it is cross-platform, import it from `home-manager/shared/default.nix`

### Complex Module (directory)
1. Create directory:
   ```
   home-manager/<platform>/app/
   ├── default.nix    # Entry point
   ├── config.yaml    # Config files
   └── script.sh      # Scripts
   ```
2. Import in `frank.nix`: `imports = [ ./app ];`

### Modular Splitting Pattern
For complex configs, split by concern:
```nix
# default.nix
{ lib, ... }:
{
  imports = [ ./binds.nix ./layout.nix ./rules.nix ];
  programs.app.settings = lib.mkMerge [ /* merged from imports */ ];
}
```
Examples: `nixos/umbriel/`, `nixos/noctalia/`

## Configuration Patterns

### Script Embedding
For NixOS Home Manager services, wrap `pkgs.runtime-tools` binaries with explicit `PATH` and use `hmLib.mkGraphicalUserService` from `home-manager/nixos/lib.nix`:

```nix
let
  hmLib = import ../lib.nix;
  myWrapper = pkgs.writeShellScript "name" ''
    export PATH="${lib.makeBinPath [ pkgs.foo pkgs.bar ]}:$PATH"
    exec ${pkgs.runtime-tools}/bin/name "$@"
  '';
in {
  systemd.user.services.my-service = hmLib.mkGraphicalUserService {
    description = "My service";
    execStart = "${myWrapper}";
  };
}
```

Or with variable replacement:
```nix
home.file.".local/share/script.sh" = {
  source = pkgs.replaceVars ./script.sh {
    tool = "${pkgs.tool}";
  };
  executable = true;
};
```

### Creating User Services (NixOS)
```nix
systemd.user.services.my-service = {
  Unit = {
    Description = "My service";
    After = [ "graphical-session.target" ];
    PartOf = [ "graphical-session.target" ];
  };
  Service = {
    Type = "simple";
    ExecStart = "${myScript}";
    Restart = "on-failure";
    RestartSec = "5";
  };
  Install.WantedBy = [ "graphical-session.target" ];
};
```
Check status: `systemctl --user status my-service`

### Event Monitoring Service Pattern
For services watching system events:
```nix
let
  watcherScript = pkgs.writeShellScript "watcher" ''
    udevadm monitor --udev --subsystem-match=drm | while read -r line; do
      if echo "$line" | grep -q "change"; then
        sleep 2  # Debounce
        some-action
      fi
    done
  '';
in { /* service definition */ }
```
Used in: `nixos/umbriel/` (power-mode watcher), `nixos/audio-idle-inhibit/`

## Adding Packages

**NixOS user packages:**
- If module exists (e.g., `shared/worktrunk.nix`), add `home.packages` there
- Otherwise add to `nixos/packages.nix`

**Darwin user packages:**
- CLI tools: `darwin/packages.nix`
- Shared modules apply automatically

## Shared Resources

### Shared Appearance (`shared/appearance.nix`)
Single source of truth for fonts, cursor, opacity, and TTY palette on NixOS:
- Imported by `modules/theming/default.nix`, `home-manager/nixos/appearance.nix`, and
  Noctalia's font/cursor-aware modules (`gtk.nix`, `qt.nix`, `theme.nix`, `emacs.nix`,
  `vscode.nix`, `zed.nix`, `xresources.nix`).
- Runtime app colors are rendered directly by Noctalia (`home-manager/nixos/noctalia/`).
  Ghostty/GTK/Qt/Umbriel/btop use built-in or shipped templates; Vicinae/Zed/Zen/VS Code/lazygit/fzf/Starship
  use pinned community inputs; Nushell, Xresources, and GtkSourceView use local templates.

### Wallpapers (`nixos/wallpapers/default.nix`)
```nix
{ light = ./mountain.jpg; dark = ./mountain_dark.jpg; }
```
**Imported by:** `nixos/noctalia/wallpaper.nix`
