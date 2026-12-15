package agentwire

import "time"

// Une capture de journal : ce que l'agent a lu des dernières lignes d'une
// unité au moment d'un échec, déjà masqué (R-G1-3). Le serveur ne masque
// rien : il ne connaît pas les valeurs de l'.env (R-SEC-1).
type LogCapture struct {
	Unit       string   `json:"unit"`
	Reason     string   `json:"reason"`
	CapturedAt int64    `json:"captured_at"`
	Lines      []string `json:"lines"`
	// Des lignes de la fin ont été écartées pour tenir dans MaxCaptureBytes.
	Truncated bool `json:"truncated,omitempty"`
	// Ce que le masquage a couvert : CaptureMaskingEnv quand chaque valeur de
	// l'.env l'était, CaptureMaskingPartial quand une valeur trop courte
	// (redact.MinSecretBytes) ou un .env illisible laisse une part visible.
	Masking string `json:"masking"`
	// Le serveur a remplacé un caractère d'une ligne (untrusted.Strip). Posé
	// par lui seul : json:"-" l'empêche de venir de l'agent ou d'y repartir.
	Stripped bool `json:"-"`
}

// LogCaptureOf est une capture envoyée par la section log_captures du signal,
// hors de tout ordre : elle dit de quel service elle vient.
type LogCaptureOf struct {
	ServiceID string `json:"service_id"`
	LogCapture
}

// Pourquoi l'agent a pris une capture.
const (
	CaptureDeployFailed = "deploy_failed"
	CaptureRolledBack   = "rolled_back"
	CaptureUnhealthy    = "unhealthy"
	CaptureExited       = "exited"
	CaptureRestarting   = "restarting"
)

// Ce que le masquage a couvert.
const (
	CaptureMaskingEnv     = "env"
	CaptureMaskingPartial = "env_partial"
)

// Ce qu'une capture porte au plus : cinquante lignes, huit Kio ; un rapport,
// au plus une capture par unité.
const (
	MaxCaptureLines      = 50
	MaxCaptureBytes      = 8 << 10
	MaxCapturesPerReport = 64
	// MaxCaptureUnitBytes borne le nom d'une unité.
	MaxCaptureUnitBytes = 128
)

// Ce que l'alerte d'une montée revenue en arrière garde d'une capture : un
// extrait court, vingt lignes et deux Kio.
const (
	MaxAlertExcerptLines = 20
	MaxAlertExcerptBytes = 2 << 10
)

// Combien de captures le serveur garde par unité et par service, et combien de
// temps. Le nom d'unité vient de l'agent : seule la borne par service est sûre
// (16 unités à 5 captures).
const (
	MaxCapturesPerUnit    = 5
	MaxCapturesPerService = 16 * MaxCapturesPerUnit
	LogCaptureRetention   = 30 * 24 * time.Hour
	// Combien une capture peut être datée après l'heure du serveur.
	MaxCaptureFutureSkew = 5 * time.Minute
)

// IsCaptureReason dit si reason est l'une des raisons ci-dessus.
func IsCaptureReason(reason string) bool {
	switch reason {
	case CaptureDeployFailed, CaptureRolledBack, CaptureUnhealthy, CaptureExited, CaptureRestarting:
		return true
	}
	return false
}
