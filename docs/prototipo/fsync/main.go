package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func main() {
	dir := os.Args[1]
	buf := make([]byte, 64<<10)
	const n = 100
	run := func(name string, sync bool) {
		t := time.Now()
		for i := 0; i < n; i++ {
			tmp := filepath.Join(dir, fmt.Sprintf("tmp-%s-%d", name, i))
			f, _ := os.Create(tmp)
			f.Write(buf)
			if sync {
				f.Sync()
			}
			f.Close()
			os.Rename(tmp, filepath.Join(dir, fmt.Sprintf("obj-%s-%d", name, i)))
			if sync {
				d, _ := os.Open(dir)
				d.Sync()
				d.Close()
			}
		}
		fmt.Printf("%-22s %v por objeto de 64 KiB\n", name, time.Since(t)/n)
	}
	run("sem fsync", false)
	run("fsync arquivo+dir", true)
}
