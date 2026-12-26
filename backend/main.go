// Development-only API pilot. No production ingress or database migrations.
package main

import (
	"flag"
	"log"
	"os"

	"app/bootstrap"
)

func main() {
	request := flag.Bool("request", false, "serve one JSON request from stdin for the PHP comparison suite")
	port := flag.Int("port", 0, "serve the development API on this loopback port")
	flag.Parse()
	if *request == (*port != 0) || *port < 0 || *port > 65535 {
		flag.Usage()
		os.Exit(2)
	}
	if err := bootstrap.Run(*port); err != nil {
		log.Fatal(err)
	}
}
