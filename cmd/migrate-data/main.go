// migrate-data — data-migration інструмент схеми v4 (крок b).
//
//	go run ./cmd/migrate-data            # backfill credential_id (ідемпотентно) + статистика
//	go run ./cmd/migrate-data -report    # лише стан _migration_manual_review
//	go run ./cmd/migrate-data -apply-resolved
//	    # перенести рішення людини (resolved_credential_id) у цільові таблиці
//
// Звичайно викликається автоматично з `cmd/migrate -cmd up` між 000019 і
// 000020. Нічого не вгадує: неоднозначні рядки йдуть у _migration_manual_review.
package main

import (
	"flag"
	"log"
	"os"

	"github.com/joho/godotenv"
	"github.com/okochadmytro/tradetracker/internal/config"
	"github.com/okochadmytro/tradetracker/internal/database"
	"github.com/okochadmytro/tradetracker/internal/datamigrate"
)

func main() {
	report := flag.Bool("report", false, "лише вивести стан _migration_manual_review")
	apply := flag.Bool("apply-resolved", false, "застосувати resolved_credential_id з _migration_manual_review")
	flag.Parse()

	_ = godotenv.Load()
	db, err := database.Connect(config.Load())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	switch {
	case *apply:
		n, err := datamigrate.ApplyResolved(db)
		if err != nil {
			log.Fatalf("apply-resolved: %v (applied before error: %d)", err, n)
		}
		log.Printf("applied %d resolved rows", n)
	case *report:
		// нічого — нижче друкується підсумок
	default:
		st, err := datamigrate.Run(db)
		if err != nil {
			log.Fatalf("backfill: %v", err)
		}
		st.Print(os.Stdout)
	}

	rows, err := datamigrate.Review(db)
	if err != nil {
		log.Fatalf("review: %v", err)
	}
	datamigrate.PrintReview(os.Stdout, rows)
}
