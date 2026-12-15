import "./termsvc.css";
import { ThemeManager, watchSecrets } from "@shared";

watchSecrets();
export const themes = new ThemeManager({ module: "termsvc", default: "dark" });
themes.apply();
