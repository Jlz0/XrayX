package main

import (
	log "github.com/sirupsen/logrus"

	"github.com/Jlz0/XrayX/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		log.Fatal(err)
	}
}
