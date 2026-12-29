package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/SFLuv/app/backend/bootstrap"
)

// How long a stopping server waits for requests and payouts to finish. Together
// they are kept just under five minutes: the platform has to be told to allow
// that long before it kills the process (RAILWAY_DEPLOYMENT_DRAINING_SECONDS=300
// on Railway). Cut off sooner, payouts still settle from the chain, only later.
const (
	requestDrainTimeout = 4 * time.Minute
	totalDrainTimeout   = 290 * time.Second
)

func main() {
	bootstrap.LoadEnv()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pools, err := bootstrap.OpenDBPools(true)
	if err != nil {
		log.Fatal(err)
	}
	defer pools.Close()

	appLogger, err := bootstrap.NewAppLogger()
	if err != nil {
		log.Fatal(fmt.Sprintf("error initializing app logger: %s", err))
	}
	defer appLogger.Close()

	if err := bootstrap.RunPendingMigrations(ctx, pools, appLogger); err != nil {
		log.Fatal(err)
	}

	bootstrap.WarnOnMissingPublicConfig(appLogger)

	server, err := bootstrap.NewServer(ctx, pools, appLogger)
	if err != nil {
		log.Fatal(err)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	certFile := os.Getenv("TLS_CERT_FILE")
	keyFile := os.Getenv("TLS_KEY_FILE")
	tlsPort := os.Getenv("TLS_PORT")
	if tlsPort == "" {
		tlsPort = "8443"
	}
	servers := []*http.Server{{Addr: fmt.Sprintf(":%s", port), Handler: server.Handler}}
	if certFile != "" && keyFile != "" {
		tlsSrv := &http.Server{Addr: fmt.Sprintf(":%s", tlsPort), Handler: server.Handler}
		servers = append(servers, tlsSrv)
		go func() {
			fmt.Printf("now listening on TLS port %s\n", tlsPort)
			if err := tlsSrv.ListenAndServeTLS(certFile, keyFile); err != http.ErrServerClosed {
				fmt.Println(err)
			}
		}()
	}

	// ListenAndServe returns the moment a shutdown starts, not when it is done,
	// so the process waits here for what is still running.
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		// A second interrupt stops the process at once.
		stop()
		drain(servers, server)
	}()

	fmt.Printf("now listening on port %s\n", port)
	if err := servers[0].ListenAndServe(); err != http.ErrServerClosed {
		fmt.Println(err)
		return
	}
	<-drained
}

// drain stops taking requests, lets the ones being answered finish, then waits
// for payouts running outside any request. The database stays open throughout.
func drain(servers []*http.Server, server *bootstrap.Server) {
	fmt.Println("\nshutting down: finishing requests and payouts...")
	started := time.Now()
	totalCtx, cancel := context.WithTimeout(context.Background(), totalDrainTimeout)
	defer cancel()

	requestCtx, requestCancel := context.WithTimeout(totalCtx, requestDrainTimeout)
	defer requestCancel()
	var wg sync.WaitGroup
	for _, srv := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := srv.Shutdown(requestCtx); err != nil {
				fmt.Printf("shutdown: requests on %s were still running: %s\n", srv.Addr, err)
			}
		}()
	}
	wg.Wait()

	if err := server.DrainPayouts(totalCtx); err != nil {
		fmt.Printf("shutdown: payouts were still running; they will be settled from the chain: %s\n", err)
	}
	fmt.Printf("shutdown: done in %s\n", time.Since(started).Round(time.Millisecond))
}
