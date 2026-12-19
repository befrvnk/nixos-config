{
  lib,
  stdenv,
  stdenvNoCC,
  fetchurl,
  alsa-lib,
  asar,
  at-spi2-atk,
  at-spi2-core,
  atk,
  autoPatchelfHook,
  cairo,
  copyDesktopItems,
  cups,
  dbus,
  expat,
  glib,
  gsettings-desktop-schemas,
  gtk3,
  libGL,
  libgbm,
  libnotify,
  libpulseaudio,
  libsecret,
  libx11,
  libxcb,
  libxcomposite,
  libxdamage,
  libxext,
  libxfixes,
  libxkbcommon,
  libxrandr,
  makeDesktopItem,
  makeBinaryWrapper,
  makeShellWrapper,
  nspr,
  nss,
  pango,
  pipewire,
  systemdLibs,
  unzip,
  wrapGAppsHook3,
}:

let
  version = "2.42.0";
  releaseId = "6194469217894400";
  baseUrl = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${version}-${releaseId}";

  sources = {
    aarch64-darwin = {
      url = "${baseUrl}/darwin-arm/Antigravity.zip";
      hash = "sha256-LDFiwwBnvM9Sr2zPu3FIj63z7bOxGFdhKBVMV7B6Si8=";
    };
    x86_64-darwin = {
      url = "${baseUrl}/darwin-x64/Antigravity.zip";
      hash = "sha256-tFDro2xqUr4sD7wU2/OpAUOQZ9qgA7Z1v6Qk+MFEzj4=";
    };
    aarch64-linux = {
      url = "${baseUrl}/linux-arm/Antigravity.tar.gz";
      hash = "sha256-DBIIu72uxVtd8IDwlk0K2RddE+PXDe+C/khY1UnYkXU=";
    };
    x86_64-linux = {
      url = "${baseUrl}/linux-x64/Antigravity.tar.gz";
      hash = "sha256-PWdjZbr1YgWE3dgeFPJbYtaIb43XUwXsBtKCfL+Jh7I=";
    };
  };

  source =
    sources.${stdenv.hostPlatform.system}
      or (throw "google-antigravity: unsupported system ${stdenv.hostPlatform.system}");

  meta = {
    description = "Desktop environment for managing multiple autonomous agents across independent projects";
    homepage = "https://antigravity.google";
    changelog = "https://antigravity.google/changelog";
    downloadPage = "https://antigravity.google/download";
    license = lib.licenses.unfree;
    mainProgram = "antigravity";
    platforms = lib.attrNames sources;
    sourceProvenance = with lib.sourceTypes; [ binaryNativeCode ];
  };
in
if stdenv.hostPlatform.isDarwin then
  stdenvNoCC.mkDerivation {
    pname = "google-antigravity";
    inherit version meta;

    src = fetchurl source;

    dontUnpack = true;
    dontPatchShebangs = true;

    nativeBuildInputs = [
      makeBinaryWrapper
      unzip
    ];

    installPhase = ''
      runHook preInstall

      app_src="$TMPDIR/antigravity"
      mkdir -p "$app_src" "$out/Applications" "$out/bin"
      unzip -q "$src" -d "$app_src"

      cp -R "$app_src/Antigravity.app" "$out/Applications/"

      makeBinaryWrapper \
        "$out/Applications/Antigravity.app/Contents/MacOS/Antigravity" \
        "$out/bin/antigravity"

      ln -s "$out/bin/antigravity" "$out/bin/agy"

      runHook postInstall
    '';

    doInstallCheck = true;
    installCheckPhase = ''
      test -d "$out/Applications/Antigravity.app"
      test -x "$out/Applications/Antigravity.app/Contents/MacOS/Antigravity"
      test -x "$out/bin/antigravity"
      test -L "$out/bin/agy"
    '';
  }
else
  stdenv.mkDerivation {
    pname = "google-antigravity";
    inherit version meta;

    src = fetchurl source;

    __structuredAttrs = true;
    strictDeps = true;

    nativeBuildInputs = [
      asar
      autoPatchelfHook
      copyDesktopItems
      makeShellWrapper
      wrapGAppsHook3
    ];

    buildInputs = [
      alsa-lib
      at-spi2-atk
      at-spi2-core
      atk
      cairo
      cups
      dbus
      expat
      glib
      gsettings-desktop-schemas
      gtk3
      libgbm
      libx11
      libxcb
      libxcomposite
      libxdamage
      libxext
      libxfixes
      libxkbcommon
      libxrandr
      nspr
      nss
      pango
      systemdLibs
    ];

    # Loaded with dlopen() by the main binary, so autoPatchelfHook cannot detect them.
    runtimeDependencies = map lib.getLib [
      libnotify
      libpulseaudio
      libsecret
      pipewire
    ];
    appendRunpaths = [ "${lib.getLib libGL}/lib" ];

    # The wrapper is created in postFixup to add the Wayland flags.
    dontWrapGApps = true;

    desktopItems = [
      (makeDesktopItem {
        name = "antigravity-app";
        desktopName = "Antigravity";
        comment = "Manage multiple autonomous agents across independent projects";
        exec = "antigravity %U";
        icon = "antigravity";
        categories = [ "Development" ];
        mimeTypes = [ "x-scheme-handler/antigravity" ];
        startupWMClass = "antigravity";
      })
    ];

    installPhase = ''
      runHook preInstall

      mkdir -p "$out/share/antigravity"
      cp -r . "$out/share/antigravity"

      asar extract-file resources/app.asar icon.png
      install -Dm644 icon.png "$out/share/icons/hicolor/512x512/apps/antigravity.png"

      runHook postInstall
    '';

    postFixup = ''
      app_bin="$out/share/antigravity/antigravity-app"
      if [ ! -x "$app_bin" ]; then
        app_bin="$out/share/antigravity/antigravity"
      fi

      makeShellWrapper "$app_bin" "$out/bin/antigravity" \
        "''${gappsWrapperArgs[@]}" \
        --add-flags "\''${NIXOS_OZONE_WL:+\''${WAYLAND_DISPLAY:+--ozone-platform-hint=auto --enable-features=WaylandWindowDecorations}}"
    '';

    doInstallCheck = true;
    installCheckPhase = ''
      test -x "$out/bin/antigravity"
      test -f "$out/share/applications/antigravity-app.desktop"
      test -f "$out/share/icons/hicolor/512x512/apps/antigravity.png"
    '';
  }
