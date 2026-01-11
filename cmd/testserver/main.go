package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Printf("Received Webhook:\nHeaders: %v\nBody: %s\n\n", r.Header, string(body))
		w.WriteHeader(http.StatusOK)
	})

	fmt.Println("Test Server listening on :8080...")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
