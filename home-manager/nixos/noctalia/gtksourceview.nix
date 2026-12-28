{
  config,
  lib,
  ...
}:
let
  runtime = "${config.xdg.stateHome}/noctalia/gtksourceview/stylix.xml";
  versions = [
    "2.0"
    "3.0"
    "4"
    "5"
  ];
in
{
  # Out-of-store data links keep the manager's search paths stable while
  # Noctalia owns one writable XML file. No app settings or source code is run.
  xdg.dataFile = lib.genAttrs' versions (version: {
    name = "gtksourceview-${version}/styles/stylix.xml";
    value.source = config.lib.file.mkOutOfStoreSymlink runtime;
  });
  programs.noctalia.settings.theme.templates.user.gtksourceview = {
    input_path = "${./gtksourceview.xml}";
    output_path = "$XDG_STATE_HOME/noctalia/gtksourceview/stylix.xml";
  };
  noctalia.prepareOutputs = [
    {
      theme = runtime;
      backup = "${config.xdg.stateHome}/noctalia/gtksourceview.pre-template.xml";
      placeholder = ''<style-scheme id="stylix" _name="Noctalia" version="1.0"></style-scheme>'';
    }
  ];
}
