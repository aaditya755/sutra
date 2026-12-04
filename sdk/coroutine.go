package sutra

import (
	"runtime"
	"runtime/debug"
)

// Workflow code runs in "coroutines": real goroutines, but only one runs at a time
// and they hand control back and forth in a fixed order. This keeps workflow code
// deterministic (same order every replay) even when it uses sutra.Go.

type coroutine struct {
	resume chan bool     // true = run, false = exit
	paused chan struct{} // the coroutine yielded or finished
	done   bool
	panicV any
	stack  []byte
}

type dispatcher struct {
	coros    []*coroutine
	progress int // bumped on every change that could unblock someone
}

// spawn adds a coroutine. It starts on the next executeUntilAllBlocked pass.
func (d *dispatcher) spawn(fn func(co *coroutine)) {
	c := &coroutine{resume: make(chan bool), paused: make(chan struct{})}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				c.panicV, c.stack = r, debug.Stack()
			}
			c.done = true
			c.paused <- struct{}{}
		}()
		if !<-c.resume {
			runtime.Goexit()
		}
		fn(c)
	}()
	d.coros = append(d.coros, c)
	d.progress++
}

// yield pauses the coroutine until the dispatcher resumes it.
func (c *coroutine) yield() {
	c.paused <- struct{}{}
	if !<-c.resume {
		runtime.Goexit()
	}
}

func (c *coroutine) run() {
	c.resume <- true
	<-c.paused
}

// executeUntilAllBlocked runs coroutines in order until none can move.
// It stops early if one panics and returns that coroutine.
func (d *dispatcher) executeUntilAllBlocked() *coroutine {
	for {
		before := d.progress
		for i := 0; i < len(d.coros); i++ { // len may grow as coroutines spawn others
			c := d.coros[i]
			if c.done {
				continue
			}
			c.run()
			if c.panicV != nil {
				return c
			}
			if c.done {
				d.progress++
			}
		}
		if d.progress == before {
			return nil
		}
	}
}

// close ends every coroutine still alive (they are blocked; we drop them).
func (d *dispatcher) close() {
	for _, c := range d.coros {
		if !c.done {
			c.resume <- false
			<-c.paused
		}
	}
}
