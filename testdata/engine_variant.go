package main

import "akproxy/engine"

// Only compiled into the RC fixture. Give the same valid PE/ELF image a
// different content digest without modifying the release input on disk.
func init() { engine.Image = append(engine.Image, 0) }
