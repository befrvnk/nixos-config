# Kotlin Language Server - official LSP from JetBrains
# Standalone IntelliJ server distribution with a bundled JetBrains Runtime
# https://github.com/Kotlin/kotlin-lsp
{
  lib,
  stdenv,
  fetchurl,
  autoPatchelfHook,
  makeWrapper,
  unzip,
  # Linux runtime dependencies for the native launcher and bundled JBR
  alsa-lib,
  freetype,
  libX11,
  libXext,
  libXi,
  libXrender,
  libXtst,
  libxkbcommon,
  wayland,
  zlib,
}:

let
  version = "271.4960.0";

  # Each archive's SHA-256 is published next to it as <archive>.sha256.
  platformInfo = {
    x86_64-linux = {
      suffix = ".tar.gz";
      sha256 = "97f7b150f2e5fa99ef6839f9aa6c1d2a66a9abcce04b1a6d5ba1379f9ee5ebaf";
    };
    aarch64-linux = {
      suffix = "-aarch64.tar.gz";
      sha256 = "d65821b18221e2bcdcc6a482d0567ac178c3e3047d3491f2fead9fc23e55bb56";
    };
    x86_64-darwin = {
      suffix = ".sit";
      sha256 = "e82dea84a057592512e4073b396a483dbaf98846fe007d27d0a4dd6d82e82a18";
    };
    aarch64-darwin = {
      suffix = "-aarch64.sit";
      sha256 = "075d383fb5401de7c57e71599ea141b83e242f1cf73280676bf742ced5169c7e";
    };
  };

  info = platformInfo.${stdenv.hostPlatform.system};
in
stdenv.mkDerivation {
  pname = "kotlin-lsp";
  inherit version;

  src = fetchurl {
    url = "https://download.jetbrains.com/language-server/kotlin-server/${version}/kotlin-server-${version}${info.suffix}";
    inherit (info) sha256;
  };

  nativeBuildInputs = [
    makeWrapper
  ]
  ++ lib.optionals stdenv.hostPlatform.isDarwin [ unzip ]
  ++ lib.optionals stdenv.hostPlatform.isLinux [ autoPatchelfHook ];

  buildInputs = lib.optionals stdenv.hostPlatform.isLinux [
    alsa-lib
    freetype
    libX11
    libXext
    libXi
    libXrender
    libXtst
    libxkbcommon
    stdenv.cc.cc.lib
    wayland
    zlib
  ];

  # The macOS .sit archives are plain zip files.
  unpackCmd = lib.optionalString stdenv.hostPlatform.isDarwin ''unzip -q "$curSrc"'';

  sourceRoot = "kotlin-server-${version}";

  # bin/intellij-server is a native launcher that locates the bundled JBR,
  # VM options and classpath relative to its own (store) path.
  installPhase = ''
    runHook preInstall

    mkdir -p $out/libexec
    cp -r . $out/libexec/kotlin-lsp
    makeWrapper $out/libexec/kotlin-lsp/bin/intellij-server $out/bin/kotlin-lsp

    runHook postInstall
  '';

  # Don't strip the bundled JBR or the signed macOS launchers
  dontStrip = true;

  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    $out/bin/kotlin-lsp --version | grep -F "${version}"
    runHook postInstallCheck
  '';

  meta = {
    description = "Official Kotlin Language Server from JetBrains";
    homepage = "https://github.com/Kotlin/kotlin-lsp";
    license = lib.licenses.asl20;
    platforms = builtins.attrNames platformInfo;
    mainProgram = "kotlin-lsp";
    sourceProvenance = [ lib.sourceTypes.binaryNativeCode ];
  };
}
