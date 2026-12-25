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
  version = "271.6135.0";

  # Each archive's SHA-256 is published next to it as <archive>.sha256.
  platformInfo = {
    x86_64-linux = {
      suffix = ".tar.gz";
      sha256 = "e0407b58bd94622dad6ceb8752cb146b970fdaa12ee6ea8d34d36a1b1f9fd08d";
    };
    aarch64-linux = {
      suffix = "-aarch64.tar.gz";
      sha256 = "275753f169c46c596d09caae44858077b625a57e164ddea5273441b7fd783353";
    };
    x86_64-darwin = {
      suffix = ".sit";
      sha256 = "cce783ac0fc597393cbe50b5fc932be447ce08416f7e128ab966d55b3bf9cc5f";
    };
    aarch64-darwin = {
      suffix = "-aarch64.sit";
      sha256 = "12292300886d9c796b7fa85aebf9d20ad48817777f5e236c287f0a3bb092cb9e";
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
