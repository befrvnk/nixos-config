/* Headless style-manager probe; one GTK major per process, no application init. */

#define _POSIX_C_SOURCE 200809L

#include <dlfcn.h>
#include <stdio.h>
#include <string.h>

static void print_json_string_or_null(const char *s) {
  if (s == NULL) {
    fputs("null", stdout);
    return;
  }
  putchar('"');
  for (const unsigned char *p = (const unsigned char *)s; *p != '\0'; p++) {
    switch (*p) {
    case '"':
      fputs("\\\"", stdout);
      break;
    case '\\':
      fputs("\\\\", stdout);
      break;
    case '\b':
      fputs("\\b", stdout);
      break;
    case '\f':
      fputs("\\f", stdout);
      break;
    case '\n':
      fputs("\\n", stdout);
      break;
    case '\r':
      fputs("\\r", stdout);
      break;
    case '\t':
      fputs("\\t", stdout);
      break;
    default:
      if (*p < 0x20) {
        fprintf(stdout, "\\u%04x", *p);
      } else {
        putchar(*p);
      }
      break;
    }
  }
  putchar('"');
}

static void *load_sym(void *handle, const char *name) {
  dlerror();
  void *sym = dlsym(handle, name);
  const char *err = dlerror();
  if (err != NULL || sym == NULL) {
    fprintf(stderr, "probe-gtksourceview: dlsym(%s): %s\n", name,
            err != NULL ? err : "symbol is null");
    return NULL;
  }
  return sym;
}

int main(int argc, char **argv) {
  if (argc != 3) {
    fprintf(stderr, "usage: %s <library> <search-dir>\n", argv[0]);
    return 2;
  }

  void *lib = dlopen(argv[1], RTLD_LAZY);
  if (lib == NULL) {
    fprintf(stderr, "probe-gtksourceview: dlopen(%s): %s\n", argv[1],
            dlerror());
    return 1;
  }

  void *sym_new = load_sym(lib, "gtk_source_style_scheme_manager_new");
  void *sym_set_path =
      load_sym(lib, "gtk_source_style_scheme_manager_set_search_path");
  void *sym_rescan =
      load_sym(lib, "gtk_source_style_scheme_manager_force_rescan");
  void *sym_get_scheme =
      load_sym(lib, "gtk_source_style_scheme_manager_get_scheme");
  void *sym_get_name = load_sym(lib, "gtk_source_style_scheme_get_name");
  void *sym_get_style = load_sym(lib, "gtk_source_style_scheme_get_style");
  void *sym_obj_get = load_sym(lib, "g_object_get");
  if (!sym_new || !sym_set_path || !sym_rescan || !sym_get_scheme ||
      !sym_get_name || !sym_get_style || !sym_obj_get) {
    dlclose(lib);
    return 1;
  }

  void *(*manager_new)(void);
  void (*manager_set_search_path)(void *, const char *const *);
  void (*manager_force_rescan)(void *);
  void *(*manager_get_scheme)(void *, const char *);
  const char *(*scheme_get_name)(void *);
  void *(*scheme_get_style)(void *, const char *);
  void (*object_get)(void *, const char *, ...);

  memcpy(&manager_new, &sym_new, sizeof(manager_new));
  memcpy(&manager_set_search_path, &sym_set_path,
         sizeof(manager_set_search_path));
  memcpy(&manager_force_rescan, &sym_rescan, sizeof(manager_force_rescan));
  memcpy(&manager_get_scheme, &sym_get_scheme, sizeof(manager_get_scheme));
  memcpy(&scheme_get_name, &sym_get_name, sizeof(scheme_get_name));
  memcpy(&scheme_get_style, &sym_get_style, sizeof(scheme_get_style));
  memcpy(&object_get, &sym_obj_get, sizeof(object_get));

  void *manager = manager_new();
  const char *paths[2] = {argv[2], NULL};
  manager_set_search_path(manager, paths);
  manager_force_rescan(manager);
  void *scheme = manager_get_scheme(manager, "stylix");
  if (scheme == NULL) {
    fprintf(stderr,
            "Native GtkSourceView parser did not load the legacy scheme\n");
    dlclose(lib);
    return 1;
  }

  void *style = scheme_get_style(scheme, "text");
  const char *foreground = NULL;
  const char *background = NULL;
  if (style != NULL) {
    object_get(style, "foreground", &foreground, "background", &background,
               (const char *)NULL);
  }

  fputs("{\"name\": ", stdout);
  print_json_string_or_null(scheme_get_name(scheme));
  fputs(", \"foreground\": ", stdout);
  print_json_string_or_null(foreground);
  fputs(", \"background\": ", stdout);
  print_json_string_or_null(background);
  fputs("}\n", stdout);

  dlclose(lib);
  return 0;
}
