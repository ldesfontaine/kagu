import { useCallback, useEffect, useRef, useState } from "react";

import { ApiError, failureOf } from "../api/client";
import { containerLogStreamPath, fetchContainerLogs, type LogLine } from "../api/containers";
import { useT } from "../i18n/context";
import { useOfflineMachines } from "./AgentGate";
import { formatClock } from "../lib/time";
import { Button } from "./Button";
import { Failure } from "./Failure";
import { Pill } from "./Pill";
import "./LogViewer.scss";

// Le navigateur garde ce nombre de lignes ; au-delà il coupe en tête.
const maxLines = 1200;
const trimTo = 800;
const tail = 100;

// L'agent coupe un suivi à 15 minutes (dockerwatch.MaxFollowDuration) : une
// fin qui tombe après ce délai n'est pas voulue, le suivi se rouvre.
const followLimitMs = 15 * 60 * 1000;

type Status = "connecting" | "live" | "fallback" | "ended" | "error";

interface Shown extends LogLine {
  key: number;
}

// Les journaux d'un conteneur arrivent par l'agent de sa machine : tant
// qu'il ne répond pas, la raison se dit à la place de la visionneuse.
export function LogViewer({ containerID, machineID }: { containerID: string; machineID: string }) {
  const t = useT();
  const offline = useOfflineMachines([machineID]);
  if (offline === null) {
    return null;
  }
  if (offline.length > 0) {
    return (
      <p className="secondary logs-offline" role="note">
        {t("agent.offline_reason")}
      </p>
    );
  }
  return <LiveLogs containerID={containerID} />;
}

// La visionneuse : le direct par SSE, le repli sur le tirage unique si le
// direct échoue avant la première ligne, l'autodéfilement tant que
// l'opérateur reste en bas. Un flux qui se ferme ou échoue ne se suit
// plus : le bouton repropose « Suivre », qui retente.
function LiveLogs({ containerID }: { containerID: string }) {
  const t = useT();
  const [lines, setLines] = useState<Shown[]>([]);
  const [status, setStatus] = useState<Status>("connecting");
  const [error, setError] = useState<ApiError | null>(null);
  const [following, setFollowing] = useState(true);
  const [reopened, setReopened] = useState(0);
  const nextKey = useRef(1);
  const stickToBottom = useRef(true);
  const pane = useRef<HTMLDivElement>(null);

  const append = useCallback((added: LogLine[]) => {
    setLines((current) => {
      const merged = current.concat(added.map((line) => ({ ...line, key: nextKey.current++ })));
      return merged.length > maxLines ? merged.slice(-trimTo) : merged;
    });
  }, []);

  const fetchOnce = useCallback(() => {
    setStatus("connecting");
    fetchContainerLogs(containerID, tail)
      .then((response) => {
        setLines(response.lines.map((line) => ({ ...line, key: nextKey.current++ })));
        setStatus("fallback");
      })
      .catch((failure: unknown) => {
        setError(failureOf(failure));
        setStatus("error");
      });
  }, [containerID]);

  useEffect(() => {
    if (!following) {
      return;
    }
    setLines([]);
    setError(null);
    setStatus("connecting");
    let received = false;
    const openedAt = Date.now();
    // Un identifiant qui n'en a pas la forme : rien ne part, l'erreur se dit.
    let path: string;
    try {
      path = containerLogStreamPath(containerID, tail);
    } catch (failure) {
      setFollowing(false);
      setError(failureOf(failure));
      setStatus("error");
      return;
    }
    const source = new EventSource(path);
    source.addEventListener("line", (event: MessageEvent<string>) => {
      received = true;
      setStatus("live");
      append([JSON.parse(event.data) as LogLine]);
    });
    source.addEventListener("end", (event: MessageEvent<string>) => {
      source.close();
      const payload = JSON.parse(event.data) as { error?: string };
      if (!payload.error && Date.now() - openedAt >= followLimitMs) {
        setReopened((count) => count + 1);
        return;
      }
      setFollowing(false);
      if (payload.error) {
        setError(new ApiError(502, payload.error));
        setStatus("error");
      } else {
        setStatus("ended");
      }
    });
    source.onerror = () => {
      source.close();
      setFollowing(false);
      if (!received) {
        fetchOnce();
      } else {
        setStatus("ended");
      }
    };
    return () => source.close();
  }, [containerID, following, reopened, append, fetchOnce]);

  useEffect(() => {
    const element = pane.current;
    if (element && stickToBottom.current) {
      element.scrollTop = element.scrollHeight;
    }
  }, [lines]);

  const onScroll = () => {
    const element = pane.current;
    if (element) {
      stickToBottom.current = element.scrollHeight - element.scrollTop - element.clientHeight < 24;
    }
  };

  return (
    <div className="logs">
      <div className="table-bar">
        <LogStatus status={status} />
        {following ? (
          <Button small icon="pause" onClick={() => setFollowing(false)}>
            {t("container.logs_stop")}
          </Button>
        ) : (
          <Button small icon="refresh" onClick={() => setFollowing(true)}>
            {t("container.logs_follow")}
          </Button>
        )}
      </div>
      {error !== null && <Failure error={error} />}
      <div className="logs-pane mono" ref={pane} onScroll={onScroll}>
        {lines.length === 0 && status !== "connecting" && <span className="muted">{t("container.logs_empty")}</span>}
        {lines.map((line) => (
          <div className={line.stream === "stderr" ? "log-line stderr" : "log-line"} key={line.key}>
            {line.at !== null && <span className="log-at">{formatClock(line.at)}</span>}
            <span className="log-text">{line.text}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

function LogStatus({ status }: { status: Status }) {
  const t = useT();
  switch (status) {
    case "live":
      return <Pill tone="ok">{t("container.logs_live")}</Pill>;
    case "fallback":
      return <Pill tone="neutral">{t("container.logs_fallback")}</Pill>;
    case "ended":
      return <Pill tone="neutral">{t("container.logs_paused")}</Pill>;
    case "error":
      return <Pill tone="danger">{t("container.logs_paused")}</Pill>;
    default:
      return (
        <Pill tone="accent" dot={false}>
          {t("container.logs_connecting")}
        </Pill>
      );
  }
}
