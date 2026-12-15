// web/termsvc/js/main.ts
import { ThemeManager, watchSecrets } from "/shared/dist/shared.mjs";
watchSecrets();
var themes = new ThemeManager({ module: "termsvc", default: "dark" });
themes.apply();
export {
  themes
};
