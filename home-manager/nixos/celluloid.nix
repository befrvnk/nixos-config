{ pkgs, ... }:
{
  home.packages = [ pkgs.celluloid ];

  # Enable zero-copy VA-API hardware video decoding inside Celluloid's embedded
  # libmpv renderer (Celluloid renders into GTK4 GLArea via vo=libmpv, so
  # vo=dmabuf-wayland is not applicable; hwdec=vaapi avoids CPU decode and falls
  # back to software for unsupported codecs).
  dconf.settings."io/github/celluloid-player/celluloid" = {
    mpv-options = "hwdec=vaapi";
  };
}
