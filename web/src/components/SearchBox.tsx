import type { KeyboardEvent, Ref } from "react";
import { Link } from "react-router";

import { useT } from "../i18n/context";
import type { SearchGroup } from "../lib/search";
import { Icon } from "./Icon";
import "./SearchBox.scss";

// La recherche de la barre (06 §1.1, §3) : un champ, puis les résultats
// groupés par sorte, chacun avec où il est. Entrée ouvre la recherche à
// plat ; Échap vide le champ. groups null : les listes se lisent encore ;
// vide avec un texte tapé : rien ne porte ce nom.
export function SearchBox({
  query,
  onQuery,
  groups,
  onSubmit,
  inputRef,
}: {
  query: string;
  onQuery: (query: string) => void;
  groups: readonly SearchGroup[] | null;
  onSubmit: () => void;
  inputRef?: Ref<HTMLInputElement>;
}) {
  const t = useT();
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter" && query.trim() !== "") {
      event.preventDefault();
      onSubmit();
    }
    if (event.key === "Escape") {
      onQuery("");
    }
  };
  const typed = query.trim() !== "";
  return (
    <div className="search-box" role="search">
      <label className="search-field">
        <Icon name="search" />
        <input
          ref={inputRef}
          type="search"
          value={query}
          placeholder={t("nav.search")}
          title={t("search.placeholder")}
          aria-label={t("nav.search")}
          aria-keyshortcuts="Control+K"
          autoComplete="off"
          onChange={(event) => onQuery(event.target.value)}
          onKeyDown={onKeyDown}
        />
        <kbd className="search-shortcut">{t("search.shortcut")}</kbd>
      </label>
      {typed && groups !== null && (
        <div className="search-results">
          {groups.length === 0 && <p className="search-none">{t("search.none")}</p>}
          {groups.map((group) => (
            <section key={group.kind} className="search-group" aria-label={t(`search.group_${group.kind}`)}>
              <span className="search-group-title">{t(`search.group_${group.kind}`)}</span>
              <ul>
                {group.hits.map((hit) => (
                  <li key={hit.key}>
                    <Link className="search-hit" to={hit.to} onClick={() => onQuery("")}>
                      <span className="search-hit-name">{hit.name}</span>
                      {hit.where !== "" && <span className="search-hit-where">{hit.where}</span>}
                    </Link>
                  </li>
                ))}
              </ul>
            </section>
          ))}
          <button type="button" className="search-all" onClick={onSubmit}>
            {t("search.all", query.trim())}
          </button>
        </div>
      )}
    </div>
  );
}
