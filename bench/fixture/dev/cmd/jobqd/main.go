package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"

	"jobq/api"
	"jobq/queue"
	"jobq/store"
)

func main() {
	addr := env("JOBQD_ADDR", "127.0.0.1:8080")
	dataDir := env("JOBQD_DATA", "data")
	tokens := strings.Split(os.Getenv("JOBQD_TOKENS"), ",")
	if len(tokens) == 1 && tokens[0] == "" {
		log.Fatal("JOBQD_TOKENS must list at least one token")
	}

	st, err := store.New(dataDir)
	if err != nil {
		log.Fatal(err)
	}
	q := queue.New(queue.Cfg{Workers: 4, QueueSize: 256}, queue.SystemClock{}, st, upper)
	srv := api.NewServer(q, st, tokens)

	log.Printf("jobqd listening on %s, data in %s", addr, st.Dir())
	log.Fatal(http.ListenAndServe(addr, srv.Handler()))
}

func upper(ctx context.Context, j queue.Job) ([]byte, error) {
	return []byte(strings.ToUpper(j.Payload)), nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
