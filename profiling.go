package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/pprof"
	"sync"
	"syscall"
	"time"

	"github.com/undefinedopcode/zeropoint/web"
)

// profileEnv names a directory: with it set, SIGUSR1 starts profiling
// and the next SIGUSR1 stops it, writing a Go CPU profile (the engine's
// time: scripts, layout, painting) and a JS one (the page's functions)
// there. For finding what makes a page slow; off unless asked for.
const profileEnv = "PUDDLEJUMPER_PROFILE"

func startProfileToggle() {
	dir := os.Getenv(profileEnv)
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("puddle-jumper: profiling: %v", err)
		return
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGUSR1)
	log.Printf("puddle-jumper: profiling: kill -USR1 %d to start, again to stop; profiles in %s", os.Getpid(), dir)
	go func() {
		var p *profiling
		for range ch {
			if p == nil {
				var err error
				if p, err = startProfiling(dir); err != nil {
					log.Printf("puddle-jumper: profiling: %v", err)
				}
				continue
			}
			p.stop()
			p = nil
		}
	}()
}

type profiling struct {
	goFile, jsFile *os.File
	once           sync.Once
}

func startProfiling(dir string) (*profiling, error) {
	stamp := time.Now().Format("20060102-150405")
	goFile, err := os.Create(filepath.Join(dir, "go-"+stamp+".prof"))
	if err != nil {
		return nil, err
	}
	jsFile, err := os.Create(filepath.Join(dir, "js-"+stamp+".prof"))
	if err != nil {
		goFile.Close()
		return nil, err
	}
	if err := pprof.StartCPUProfile(goFile); err != nil {
		goFile.Close()
		jsFile.Close()
		return nil, fmt.Errorf("go profile: %w", err)
	}
	if err := web.StartJSProfile(jsFile); err != nil {
		pprof.StopCPUProfile()
		goFile.Close()
		jsFile.Close()
		return nil, fmt.Errorf("js profile: %w", err)
	}
	log.Printf("puddle-jumper: profiling started (%s)", stamp)
	return &profiling{goFile: goFile, jsFile: jsFile}, nil
}

func (p *profiling) stop() {
	p.once.Do(func() {
		web.StopJSProfile()
		pprof.StopCPUProfile()
		p.goFile.Close()
		p.jsFile.Close()
		log.Printf("puddle-jumper: profiling stopped: %s, %s", p.goFile.Name(), p.jsFile.Name())
	})
}
