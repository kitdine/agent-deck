//go:build race

package main

func init() {
	residentPipeRaceEnabled = true
}
