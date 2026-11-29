import { type RefObject, useCallback, useEffect, useRef, useState } from "react";
import { NavLink, Outlet, useLocation, useNavigate } from "react-router";

import { useAuth, type AuthState } from "../api/auth";
import { useCounts } from "../api/counts";
import { useLive } from "../hooks/useLive";
import { useSearchGroups } from "../hooks/useSearchGroups";
import { useTheme } from "../hooks/useTheme";
import { useI18n, useT } from "../i18n/context";
import { accessLabel } from "../lib/auth";
import { nextDrawer, returnsFocus, type DrawerEvent } from "../lib/drawer";
import { menuEntries, settingsEntry, type MenuEntry } from "../lib/modules";
import { flatSearchPath } from "../lib/search";
import { Icon, Mark } from "./Icon";
import { SearchBox } from "./SearchBox";
import { Wordmark } from "./Wordmark";
import "./Layout.scss";

// L'état de l'accès est lu une fois ici : la barre latérale le dit.
export function Layout() {
  useLive();
  const access = useAuth().data;
  const drawer = useDrawer();
  useSearchShortcut(drawer);
  return (
    <div className={drawer.open ? "app drawer-open" : "app"}>
      <TopBar drawer={drawer} />
      {drawer.narrow && drawer.open && <div className="scrim" aria-hidden="true" onClick={() => drawer.close("backdrop")} />}
      <Sidebar access={access} inert={drawer.narrow && !drawer.open} search={drawer.search} />
      <main className="main" id="main" inert={drawer.narrow && drawer.open}>
        <div className="content">
          <Outlet />
        </div>
      </main>
    </div>
  );
}

// Même seuil que Layout.scss : sous 860 px, la barre latérale devient un
// tiroir.
const narrowQuery = "(max-width: 860px)";

interface Drawer {
  open: boolean;
  narrow: boolean;
  toggle: () => void;
  close: (event: DrawerEvent) => void;
  // Ouvre le tiroir sur la recherche (« Chercher », Ctrl K sur téléphone).
  openSearch: () => void;
  button: RefObject<HTMLButtonElement | null>;
  search: RefObject<HTMLInputElement | null>;
}

// L'état du tiroir et ce qui le ferme : le voile, Échap, chaque navigation,
// le retour en écran large. Ouvert, le focus entre dans le tiroir ; fermé
// par l'utilisateur, il revient au bouton menu.
function useDrawer(): Drawer {
  const [open, setOpen] = useState(false);
  const [narrow, setNarrow] = useState(() => window.matchMedia(narrowQuery).matches);
  const button = useRef<HTMLButtonElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const forSearch = useRef(false);
  const openRef = useRef(open);
  useEffect(() => {
    openRef.current = open;
  }, [open]);

  const close = useCallback((event: DrawerEvent) => {
    const wasOpen = openRef.current;
    setOpen((current) => nextDrawer(current, event));
    if (returnsFocus(wasOpen, event)) {
      button.current?.focus();
    }
  }, []);
  const toggle = useCallback(() => setOpen((current) => nextDrawer(current, "toggle")), []);
  const openSearch = useCallback(() => {
    forSearch.current = true;
    setOpen(true);
  }, []);

  const { pathname } = useLocation();
  useEffect(() => close("navigate"), [pathname, close]);

  useEffect(() => {
    const media = window.matchMedia(narrowQuery);
    const onChange = () => {
      setNarrow(media.matches);
      if (!media.matches) {
        close("wide");
      }
    };
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }, [close]);

  useEffect(() => {
    if (!open) {
      return;
    }
    if (forSearch.current) {
      forSearch.current = false;
      search.current?.focus();
    } else {
      document.querySelector<HTMLElement>("#side .nav-item")?.focus();
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        close("escape");
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open, close]);

  return { open, narrow, toggle, close, openSearch, button, search };
}

// Ctrl K (Cmd K sur Mac) mène à la recherche, de partout : le champ de la
// barre en écran large, le tiroir ouvert sur lui sur téléphone.
function useSearchShortcut(drawer: Drawer) {
  const { narrow, openSearch, search } = drawer;
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() !== "k" || !(event.ctrlKey || event.metaKey)) {
        return;
      }
      event.preventDefault();
      if (narrow) {
        openSearch();
      } else {
        search.current?.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [narrow, openSearch, search]);
}

// L'en-tête du téléphone : la marque, « Chercher » et le bouton du menu.
// Caché en écran large, où la barre latérale reste en place.
function TopBar({ drawer }: { drawer: Drawer }) {
  const t = useT();
  return (
    <header className="topbar">
      <Brand />
      <button type="button" className="menu-button search-button" aria-label={t("nav.search")} title={t("nav.search")} onClick={drawer.openSearch}>
        <Icon name="search" />
      </button>
      <button
        ref={drawer.button}
        type="button"
        className="menu-button"
        aria-label={t(drawer.open ? "nav.menu_close" : "nav.menu_open")}
        aria-expanded={drawer.open}
        aria-controls="side"
        onClick={drawer.toggle}
      >
        <Icon name={drawer.open ? "x" : "menu"} />
      </button>
    </header>
  );
}

// La marque, aussi en tête de l'écran de première configuration.
export function Brand() {
  return (
    <NavLink className="brand" to="/">
      <span className="mark">
        <Mark />
      </span>
      <Wordmark />
    </NavLink>
  );
}

// Barre latérale : marque, la recherche, puis la barre que le registre des
// modules compose (06 §1.1) avec ses compteurs en mono (rouge quand il y a
// une alerte) ; en bas Paramètres, thème, langue et compte.
function Sidebar({ access, inert, search }: { access: AuthState | null; inert: boolean; search: RefObject<HTMLInputElement | null> }) {
  const { t, language, languages, setLanguage } = useI18n();
  const theme = useTheme();
  const label = accessLabel(access);
  const counts = useCounts().data;
  return (
    <aside className="side" id="side" inert={inert}>
      <Brand />
      <SideSearch inputRef={search} />
      <nav className="nav">
        {menuEntries(counts).map((entry) => (
          <NavItem key={entry.key} entry={entry} />
        ))}
      </nav>
      <div className="side-foot">
        <nav className="nav">
          <NavItem entry={settingsEntry} />
        </nav>
        <div className="switches">
          <div className="theme" role="group" aria-label={t("theme.label")}>
            <button type="button" data-set-theme="light" aria-pressed={theme === "light"} aria-label={t("theme.light")} title={t("theme.light")}>
              <Icon name="sun" />
            </button>
            <button type="button" data-set-theme="dark" aria-pressed={theme === "dark"} aria-label={t("theme.dark")} title={t("theme.dark")}>
              <Icon name="moon" />
            </button>
          </div>
          <div className="theme lang" role="group" aria-label={t("language.label")}>
            {languages.map((code) => (
              <button
                key={code}
                type="button"
                className={code === language ? "active" : undefined}
                aria-current={code === language ? "true" : undefined}
                title={t(`language.${code}`)}
                aria-label={t(`language.${code}`)}
                onClick={() => void setLanguage(code)}
              >
                {code}
              </button>
            ))}
          </div>
        </div>
        {label !== null && (
          <NavLink className="account" to="/parametres">
            <span className="avatar" aria-hidden="true">
              <Icon name="shield" />
            </span>
            <span className="who">
              <b>{t(label.key)}</b>
              <span>{label.username}</span>
            </span>
          </NavLink>
        )}
      </div>
    </aside>
  );
}

// La recherche et ses résultats : Entrée ouvre la recherche à plat.
function SideSearch({ inputRef }: { inputRef: RefObject<HTMLInputElement | null> }) {
  const [query, setQuery] = useState("");
  const groups = useSearchGroups(query);
  const navigate = useNavigate();
  const submit = () => {
    void navigate(flatSearchPath(query));
    setQuery("");
  };
  return <SearchBox query={query} onQuery={setQuery} groups={groups} onSubmit={submit} inputRef={inputRef} />;
}

function NavItem({ entry }: { entry: MenuEntry }) {
  const { t } = useI18n();
  const counter = entry.counter;
  return (
    <NavLink className={({ isActive }) => (isActive ? "nav-item active" : "nav-item")} to={entry.href} end={entry.href === "/"}>
      <Icon name={entry.icon} />
      <span>{t(entry.label)}</span>
      {counter && <span className={counter.hot ? "count hot" : "count"}>{counter.value}</span>}
    </NavLink>
  );
}
