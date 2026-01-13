package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Printf("Received Webhook:\nHeaders: %v\nBody: %s\n\n", r.Header, string(body))
		w.WriteHeader(http.StatusOK)
	})

	fmt.Println("Test Server listening on :8080...")
	server := &http.Server{
		Addr:         ":8080",
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		Handler:      nil,
	}
	log.Fatal(server.ListenAndServe())
}
