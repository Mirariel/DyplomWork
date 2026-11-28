package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/joho/godotenv"
	"github.com/okochadmytro/tradetracker/internal/config"
	"github.com/okochadmytro/tradetracker/internal/database"
	"github.com/okochadmytro/tradetracker/internal/datamigrate"
)

func main() {
	cmd := flag.String("cmd", "up", "Команда: up | down | version | force <version>")
	steps := flag.Int("steps", 0, "Кількість кроків (0 = всі)")
	forceVersion := flag.Int("force", -1, "Примусово встановити версію міграції")
	flag.Parse()

	// Завантажуємо .env якщо є
	godotenv.Load()
	cfg := config.Load()

	dsn := fmt.Sprintf(
		"mysql://%s:%s@tcp(%s:%s)/%s?multiStatements=true",
		cfg.DBUser, cfg.DBPassword, cfg.DBHost, cfg.DBPort, cfg.DBName,
	)

	// Шлях до файлів міграцій відносно до місця запуску
	migrationsPath := "file://migrations"
	if _, err := os.Stat("migrations"); os.IsNotExist(err) {
		// Якщо запускаємо з cmd/migrate/
		migrationsPath = "file://../../migrations"
	}

	m, err := migrate.New(migrationsPath, dsn)
	if err != nil {
		log.Fatalf("migrate.New: %v", err)
	}
	defer m.Close()

	m.Log = &migLogger{}

	switch *cmd {
	case "up":
		if *steps > 0 {
			err = m.Steps(*steps)
		} else {
			err = upWithBackfill(m, cfg)
		}
		if err == migrate.ErrNoChange {
			log.Println("No new migrations to apply.")
			return
		}
	case "down":
		if *steps > 0 {
			err = m.Steps(-(*steps))
		} else {
			err = m.Down()
		}
		if err == migrate.ErrNoChange {
			log.Println("Nothing to roll back.")
			return
		}
	case "version":
		version, dirty, verErr := m.Version()
		if verErr != nil {
			log.Fatalf("version: %v", verErr)
		}
		log.Printf("Current version: %d (dirty: %v)", version, dirty)
		return
	case "force":
		if *forceVersion < 0 {
			log.Fatal("Вкажи версію: -force <version>")
		}
		err = m.Force(*forceVersion)
	default:
		log.Fatalf("Невідома команда: %s. Доступні: up, down, version, force", *cmd)
	}

	if err != nil {
		log.Fatalf("Migration error: %v", err)
	}
	log.Println("Done.")
}

// migLogger — адаптер для golang-migrate
type migLogger struct{}

func (l *migLogger) Printf(format string, v ...interface{}) {
	log.Printf("[migrate] "+format, v...)
}
func (l *migLogger) Verbose() bool { return true }

// backfillVersion — остання міграція кроку (b) схеми v4. Між нею і
// наступною (000020, constraints) виконується Go-backfill credential_id
// (internal/datamigrate): constraints не повинні блокувати backfill.
const backfillVersion = 19

// upWithBackfill: migrate → 000019, datamigrate.Run, migrate → latest.
func upWithBackfill(m *migrate.Migrate, cfg *config.Config) error {
	v, dirty, err := m.Version()
	if err != nil && err != migrate.ErrNilVersion {
		return err
	}
	if dirty {
		return fmt.Errorf("database is dirty at version %d — fix manually, then `-cmd force %d`", v, v)
	}
	if err == migrate.ErrNilVersion || v <= backfillVersion {
		if err == migrate.ErrNilVersion || v < backfillVersion {
			if err := m.Migrate(backfillVersion); err != nil && err != migrate.ErrNoChange {
				return err
			}
		}
		db, err := database.Connect(cfg)
		if err != nil {
			return err
		}
		defer db.Close()
		log.Println("[migrate-data] backfill credential_id / market_id …")
		st, err := datamigrate.Run(db)
		if err != nil {
			return fmt.Errorf("data backfill: %w", err)
		}
		st.Print(os.Stdout)
		if rows, err := datamigrate.Review(db); err == nil {
			datamigrate.PrintReview(os.Stdout, rows)
		}
	}
	return m.Up()
}
