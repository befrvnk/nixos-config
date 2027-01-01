{
  appimageTools,
  autoPatchelfHook,
  fetchurl,
  lib,
  stdenv,
  symlinkJoin,
}:

let
  pname = "t3code";
  version = "0.1.18";
  linuxX86AppImageHash = "sha256-djVZzTKDLRtku+Kf7s/ayzAKS8UbGieU4XfEWPHB9ow=";
  linuxX86CliHash = "sha256-8OEXyh/ZMZphYdtDL5nbf1HvJtWeHv213TAB6rl/dbI=";
  linuxArm64CliHash = "sha256-LKcEN/o+WrAdsMn5eo1KjpzV93SBVSKBZTbxum7Qm7U=";

  meta = {
    description = "Desktop app and CLI control plane for AI coding agents";
    homepage = "https://github.com/pingdotgg/t3code";
    changelog = "https://github.com/pingdotgg/t3code/releases/tag/v${version}";
    license = lib.licenses.mit;
    mainProgram = if stdenv.hostPlatform.isAarch64 then "t3" else pname;
    platforms = [
      "aarch64-linux"
      "x86_64-linux"
    ];
    sourceProvenance = with lib.sourceTypes; [ binaryNativeCode ];
  };

  cliArch = if stdenv.hostPlatform.isAarch64 then "arm64" else "x64";
  cliHash = if stdenv.hostPlatform.isAarch64 then linuxArm64CliHash else linuxX86CliHash;

  cli = stdenv.mkDerivation {
    pname = "${pname}-cli";
    inherit version meta;

    src = fetchurl {
      url = "https://github.com/pingdotgg/t3code/releases/download/v${version}/t3-${version}-linux-${cliArch}.tar.gz";
      hash = cliHash;
    };

    nativeBuildInputs = [ autoPatchelfHook ];
    buildInputs = [ stdenv.cc.cc.lib ];

    # The bundled single-file executable embeds its JS payload and must not be stripped.
    dontStrip = true;

    # Optional musl prebuild and Vulkan transcription backend are not needed on glibc/headless hosts.
    autoPatchelfIgnoreMissingDeps = [
      "libc.musl-*.so.*"
      "libvulkan.so.1"
    ];

    installPhase = ''
      runHook preInstall

      mkdir -p "$out/libexec/t3code" "$out/bin"
      cp -a . "$out/libexec/t3code/"
      chmod +x "$out/libexec/t3code/t3"
      ln -s "$out/libexec/t3code/t3" "$out/bin/t3"

      runHook postInstall
    '';

    preFixup = ''
      while IFS= read -r dir; do
        addAutoPatchelfSearchPath "$dir"
      done < <(find "$out/libexec/t3code" -type f -name '*.so*' -printf '%h\n' | sort -u)
    '';

    doInstallCheck = true;
    installCheckPhase = ''
      runHook preInstallCheck

      test -x "$out/bin/t3"
      "$out/bin/t3" --version

      runHook postInstallCheck
    '';
  };
in
if stdenv.hostPlatform.isAarch64 then
  cli
else
  let
    appImageSrc = fetchurl {
      url = "https://github.com/pingdotgg/t3code/releases/download/v${version}/T3-Code-x86_64.AppImage";
      hash = linuxX86AppImageHash;
    };

    appimageContents = appimageTools.extract {
      inherit pname version;
      src = appImageSrc;
    };

    desktop = appimageTools.wrapType2 {
      inherit pname version meta;
      src = appImageSrc;

      extraInstallCommands = ''
        install -m 444 -D ${appimageContents}/t3code.desktop $out/share/applications/t3code.desktop
        mkdir -p $out/share/icons
        cp -a ${appimageContents}/usr/share/icons/hicolor $out/share/icons/
        substituteInPlace $out/share/applications/t3code.desktop \
          --replace-fail 'Exec=AppRun' 'Exec=${pname}'
      '';
    };
  in
  symlinkJoin {
    inherit pname version meta;
    paths = [
      desktop
      cli
    ];
    postBuild = ''
      test -x $out/bin/${pname}
      test -x $out/bin/t3
      test -e $out/share/applications/${pname}.desktop
      test -e $out/share/icons/hicolor/512x512/apps/${pname}.png
    '';
  }
