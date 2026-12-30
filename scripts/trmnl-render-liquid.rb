#!/usr/bin/env ruby
# frozen_string_literal: true

require "json"
require "liquid"
require "yaml"

if ARGV.length < 4
  warn "Usage: trmnl-render-liquid.rb <plugin_dir> <data_json_path> <device_variant> <color_depth> [output_html]"
  exit 1
end

plugin_dir, data_path, device_variant, color_depth, output_html = ARGV

settings_path = File.join(plugin_dir, "settings.yml")
full_path = File.join(plugin_dir, "full.liquid")
shared_path = File.join(plugin_dir, "shared.liquid")

settings = File.exist?(settings_path) ? (YAML.safe_load_file(settings_path) || {}) : {}
data = JSON.parse(File.read(data_path))

# LaraPaper wraps top-level JSON arrays under `data` for Liquid templates (e.g. MVG).
context =
  if data.is_a?(Array)
    { "data" => data }
  else
    data.dup
  end

custom_defaults = {}
Array(settings["custom_fields"]).each do |field|
  next unless field.is_a?(Hash) && field["keyname"]

  custom_defaults[field["keyname"]] = field["default"] if field.key?("default")
end

context["trmnl"] ||= {
  "user" => {
    "time_zone" => "Europe/Berlin",
    "time_zone_iana" => "Europe/Berlin",
    "utc_offset" => 3600
  },
  "plugin_settings" => {
    "instance_name" => settings["name"] || File.basename(plugin_dir),
    "custom_fields_values" => custom_defaults
  }
}

markup = +""
markup << File.read(shared_path) << "\n" if File.exist?(shared_path)
markup << File.read(full_path)

ENV["TZ"] = "UTC"
template = Liquid::Template.parse(markup)
rendered = template.render(context)

no_bleed = settings["no_screen_padding"].to_s == "yes"
dark_mode = settings["dark_mode"].to_s == "yes"
framework_version = settings["framework_version"].to_s
framework_version = "latest" if framework_version.empty? || framework_version == "latest"
css_url = "https://usetrmnl.com/css/#{framework_version}/plugins.css"
js_url = "https://usetrmnl.com/js/#{framework_version}/plugins.js"

screen_classes = [
  "screen",
  (no_bleed ? "screen--no-bleed" : nil),
  (dark_mode ? "screen--dark-mode" : nil),
  "screen--#{device_variant}",
  "screen--#{color_depth}",
  "screen--fonts-trmnl"
].compact.join(" ")

custom_screen_css =
  if device_variant == "kindle_voyage_portrait"
    ".screen { width: 100vw !important; height: 100vh !important; }"
  else
    ""
  end

html = <<~HTML
  <!DOCTYPE html>
  <html lang="en">
  <head>
    <meta charset="utf-8" />
    <link rel="preconnect" href="https://fonts.bunny.net" />
    <link href="https://fonts.bunny.net/css?family=Inter:300,400,500,600,700" rel="stylesheet" />
    <link rel="stylesheet" href="#{css_url}" />
    <script src="#{js_url}"></script>
    <style>
      html, body { margin: 0; padding: 0; overflow: hidden; background: #fff; }
      #{custom_screen_css}
    </style>
    <title>#{settings["name"] || File.basename(plugin_dir)}</title>
  </head>
  <body class="environment trmnl">
    <div class="#{screen_classes}">
      <div class="view view--full">
        #{rendered}
      </div>
    </div>
  </body>
  </html>
HTML

if output_html && !output_html.empty?
  File.write(output_html, html)
else
  $stdout.write(html)
end
