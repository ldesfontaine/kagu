import type { LogLine } from "../api/containers";

// Ce que la visionneuse lit d'un EventSource : de quoi le tester sans
// navigateur.
export interface LogStreamSource {
  addEventListener(type: "line" | "end", listener: (event: MessageEvent<string>) => void): void;
  onerror: ((event: Event) => void) | null;
  close(): void;
}

export interface LogStreamEvents {
  line(line: LogLine): void;
  end(payload: { error?: string }): void;
  // Le flux a lâché sans dire « end » : la visionneuse se replie.
  broken(): void;
}

// openLogStream ouvre le flux des journaux et le referme quand la page s'en
// va (pagehide). Sans cela, le navigateur coupe le flux en quittant la page,
// la coupure se lit comme une panne et tire le repli : une lecture lancée par
// une page qui part, que rien n'attend plus. Rend de quoi fermer.
export function openLogStream(open: () => LogStreamSource, page: EventTarget, events: LogStreamEvents): () => void {
  const source = open();
  const close = () => {
    page.removeEventListener("pagehide", close);
    source.close();
  };
  page.addEventListener("pagehide", close);
  source.addEventListener("line", (event) => events.line(JSON.parse(event.data) as LogLine));
  source.addEventListener("end", (event) => {
    close();
    events.end(JSON.parse(event.data) as { error?: string });
  });
  source.onerror = () => {
    close();
    events.broken();
  };
  return close;
}
