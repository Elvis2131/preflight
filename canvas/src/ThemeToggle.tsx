import { useSyncExternalStore } from "react";

// Light or dark. index.html sets it before the first picture, from this browser's choice or that of the system.
const listeners = new Set<() => void>();
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l); }; };
const isDark = () => document.documentElement.dataset.theme === "dark";

function toggle() {
  const theme = isDark() ? "light" : "dark";
  document.documentElement.dataset.theme = theme;
  try { localStorage.setItem("preflight-theme", theme); } catch { /* it lasts as long as the page */ }
  listeners.forEach((l) => l());
}

export function useTheme(): { dark: boolean; toggle: () => void } {
  return { dark: useSyncExternalStore(subscribe, isDark, () => false), toggle };
}

export function ThemeToggle() {
  const { dark, toggle } = useTheme();
  return (
    <button className="theme-toggle icon-action quiet-action" onClick={toggle}
      aria-label={dark ? "Switch to light mode" : "Switch to dark mode"}
      aria-pressed={dark} title={dark ? "Switch to light mode" : "Switch to dark mode"}>
      <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        {dark ? <><circle cx="12" cy="12" r="4" /><path d="M12 2v2 M12 20v2 M2 12h2 M20 12h2 M5 5l1.5 1.5 M17.5 17.5L19 19 M5 19l1.5-1.5 M17.5 6.5L19 5" /></>
          : <path d="M20.5 13A9 9 0 0111 3.5 9 9 0 1020.5 13z" />}
      </svg>
    </button>
  );
}
