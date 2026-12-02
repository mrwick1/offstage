//go:build !linux

package main

func runtimeDirFallback(string) bool { return false }
