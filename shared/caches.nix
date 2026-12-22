# Single source of truth for binary caches.
#
# Used by both flake.nix (nixConfig, for non-NixOS/CI consumers and the
# sudo-level trusted caches) and modules/system/core.nix (nix.settings, which
# is what actually applies at runtime on NixOS). Mirror changes in flake.nix's
# literal lists; checks.cache-trust enforces that they stay synchronized.
# The compromised Lantian endpoint/key must not be restored without a new review.
{
  # EU mirror/proxy of cache.nixos.org (Hetzner, Germany). It serves narinfos
  # signed by cache.nixos.org's own key, so no extra public key is required.
  # Its nix-cache-info Priority (39) is lower than the official cache (40), so
  # nix prefers this mirror automatically and falls back to cache.nixos.org
  # for any paths the mirror is missing.
  substituters = [
    "https://nixos.snix.store"
    "https://claude-code.cachix.org"
    "https://devenv.cachix.org"
    # Self-hosted Cloudflare R2 binary cache (Priority 42 in nix-cache-info,
    # below cache.nixos.org at 40) for locally compiled open-source packages
    # such as patched Noctalia and runtime-tools.
    "https://nix-cache.befrvnk.dev"
    "https://nix-community.cachix.org"
    "https://noctalia.cachix.org"
    "https://nixos-raspberrypi.cachix.org"
    # Upstream Umbriel compositor/portal builds; only the current `cachix` tip is
    # retained, so older pinned revisions fall back to a local compile.
    "https://umbriel.cachix.org"
    "https://vicinae.cachix.org"
    # Chaotic-Nyx CachyOS kernel builds. Priority 45 keeps cache.nixos.org (40)
    # ahead of it: this cache only fills gaps the official caches cannot.
    "https://nyx-cache.chaotic.cx/?priority=45"
  ];

  publicKeys = [
    "claude-code.cachix.org-1:YeXf2aNu7UTX8Vwrze0za1WEDS+4DuI2kVeWEE4fsRk="
    "devenv.cachix.org-1:w1cLUi8dv3hnoSPGAuibQv+f9TZLr6cv/Hm9XgU50cw="
    "nix-cache.befrvnk.dev-1:GV3GIMduyAOH+SEGNr6kCS8xxQnjAYfhFg0IMJM2XBo="
    "nix-community.cachix.org-1:mB9FSh9qf2dCimDSUo8Zy7bkq5CX+/rkCWyvRCYg3Fs="
    "nixos-raspberrypi.cachix.org-1:4iMO9LXa8BqhU+Rpg6LQKiGa2lsNh/j2oiYLNOQ5sPI="
    "umbriel.cachix.org-1:JfNq/2yg2S6D6z4Z2dVSZrZlDPQTKtexB6GAVLD98nw="
    "noctalia.cachix.org-1:pCOR47nnMEo5thcxNDtzWpOxNFQsBRglJzxWPp3dkU4="
    "nyx-cache.chaotic.cx:dJxTrgMC3V3cFfyIiBQDQorG6k1LsqurH/srpMSq7qk="
    "vicinae.cachix.org-1:1kDrfienkGHPYbkpNj1mWTr7Fm1+zcenzgTizIcI3oc="
  ];
}
