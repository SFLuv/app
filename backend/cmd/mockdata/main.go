// Command mockdata fills a local database with invented data, so development
// and testing never need a copy of production.
//
// Everyone in it is made up: names are fictional, every email address is at
// example.com (reserved, so it can never be delivered), phone numbers come from
// the 555-01xx range set aside for fiction, and wallets are hashes that nobody
// holds a key to.
//
// It builds the schema first, so it runs against empty databases. It refuses
// anything that isn't local, and any database that already has accounts in it.
//
// dev-up runs it when the local databases are missing. By hand:
//
//	DB_USER=postgres DB_BASE_URL=localhost:5432 go run ./cmd/mockdata
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/bootstrap"
	"github.com/SFLuv/app/backend/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Marker starts the comment left on each database once it's filled; the day it
// was built follows. dev-up keeps a database whose comment starts with this and
// rebuilds any other, so change it when the data changes enough that everyone
// should have the new version.
const Marker = "sfluv mock data v1"

func main() {
	log.SetFlags(0)
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-marker":
			fmt.Println(Marker)
		case "-transfers":
			printTransfers()
		default:
			log.Fatalf("mockdata: unknown argument %q", os.Args[1])
		}
		return
	}
	if err := requireLocal(); err != nil {
		log.Fatalf("mockdata: %s", err)
	}

	bootstrap.LoadEnv()
	// LoadEnv may have read a .env, so check again before connecting.
	if err := requireLocal(); err != nil {
		log.Fatalf("mockdata: %s", err)
	}

	ctx := context.Background()
	pools, err := bootstrap.OpenDBPools(false)
	if err != nil {
		log.Fatal(err)
	}
	defer pools.Close()

	appLogger, err := bootstrap.NewAppLogger()
	if err != nil {
		log.Fatalf("error initializing app logger: %s", err)
	}
	defer appLogger.Close()

	if err := requireEmpty(ctx, pools.App); err != nil {
		log.Fatalf("mockdata: %s", err)
	}
	if err := bootstrap.InitializeDatabases(ctx, pools, appLogger); err != nil {
		log.Fatal(err)
	}
	if err := bootstrap.RunPendingMigrations(ctx, pools, appLogger); err != nil {
		log.Fatal(err)
	}

	s := &seeder{
		ctx:     ctx,
		app:     db.App(pools.App, appLogger),
		bot:     db.Bot(pools.Bot),
		appPool: pools.App,
		botPool: pools.Bot,
	}
	if err := s.run(); err != nil {
		log.Fatalf("mockdata: %s", err)
	}

	for _, pool := range []*pgxpool.Pool{pools.App, pools.Bot} {
		if err := mark(ctx, pool); err != nil {
			log.Fatalf("mockdata: marking the database: %s", err)
		}
	}
	fmt.Printf("mock data ready: %d people, %d organizations, %d merchants, %d events, %d workflows\n",
		len(people), s.counts.orgs, s.counts.merchants, s.counts.events, s.counts.workflows)
}

// requireLocal refuses to run unless the configured database is on this
// machine. It fails closed: an address it can't read counts as remote.
func requireLocal() error {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("IN_PRODUCTION")), "true") {
		return fmt.Errorf("refusing to run with IN_PRODUCTION=true")
	}
	for _, key := range []string{"DATABASE_URL", "PONDER_DATABASE_URL"} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return fmt.Errorf("refusing to run with %s set; it takes DB_BASE_URL, on this machine only", key)
		}
	}
	address := strings.TrimSpace(os.Getenv("DB_BASE_URL"))
	if address == "" {
		address = strings.TrimSpace(os.Getenv("DB_URL"))
	}
	if address == "" {
		return nil // the default is localhost
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if ip := net.ParseIP(host); (ip != nil && ip.IsLoopback()) || host == "localhost" {
		return nil
	}
	return fmt.Errorf("refusing to write mock data to %q: only a database on this machine", host)
}

// requireEmpty refuses a database somebody already has accounts in. System
// accounts the migrations create (sfluv:...) don't count.
func requireEmpty(ctx context.Context, pool *pgxpool.Pool) error {
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.users') IS NOT NULL;`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	var accounts int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE id NOT LIKE 'sfluv:%';`).Scan(&accounts); err != nil {
		return err
	}
	if accounts > 0 {
		return fmt.Errorf("the database already has %d accounts; drop it first, or run dev-up with --fresh-db", accounts)
	}
	return nil
}

func mark(ctx context.Context, pool *pgxpool.Pool) error {
	var name string
	if err := pool.QueryRow(ctx, `SELECT current_database();`).Scan(&name); err != nil {
		return err
	}
	// COMMENT takes no parameters. The name is quoted, and the marker is ours.
	_, err := pool.Exec(ctx, fmt.Sprintf(`COMMENT ON DATABASE %s IS '%s, built %s';`,
		pgx.Identifier{name}.Sanitize(), Marker, time.Now().Format(time.DateOnly)))
	return err
}
