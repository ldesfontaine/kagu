package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

// isAuditVerify dit si les mots de la commande sont « audit verify ».
func isAuditVerify(args []string) bool {
	return len(args) >= 2 && args[0] == "audit" && args[1] == "verify"
}

// verifyAuditChain relit la chaîne du journal dans la base, sans le serveur :
// elle ne passe pas par la socket, qui n'a rien à en dire. Réservée à root,
// comme tout geste d'admin (R-A2-11).
func verifyAuditChain(args []string, out io.Writer, text lang.Catalog, euid int) error {
	flags := flag.NewFlagSet("admin audit verify", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	configPath := flags.String("config", config.DefaultPath, "chemin du fichier de configuration")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if euid != 0 {
		return rootOnlyRefusal(text)
	}
	cfg, _, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	stateDir, err := openStateDir(cfg.StateDir)
	if err != nil {
		return err
	}
	defer stateDir.Close()
	ctx := context.Background()
	db, err := store.OpenReadOnly(stateDir)
	if err != nil {
		return err
	}
	defer db.Close()
	return reportAuditChain(ctx, db, out, text)
}

func reportAuditChain(ctx context.Context, db *store.DB, out io.Writer, text lang.Catalog) error {
	checked, err := db.VerifyAuditChain(ctx)
	var broken *audit.ChainBreak
	if errors.As(err, &broken) {
		return &refusal{message: text.Format("admin.audit_verify_broken", broken.ID, text.Get("admin.audit_break_"+broken.Reason))}
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, text.Format("admin.audit_verify_done", checked))
	return err
}
