package eventbus

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
)

// InProcessSubscribable is an event bus running in-process subscribers
// (subscribe(..., { inProcess: true })): they run on the emitting instance
// when an event is emitted or its group released, whatever the worker mode,
// and nothing is queued for them.
type InProcessSubscribable interface {
	SubscribeInProcess(event string, sub Subscriber)
}

// SubscribeInProcess subscribes in-process where the bus supports it and as
// a regular subscriber otherwise.
func SubscribeInProcess(bus any, event string, sub Subscriber) {
	if b, ok := bus.(InProcessSubscribable); ok {
		b.SubscribeInProcess(event, sub)
		return
	}
	if b, ok := bus.(Subscribable); ok {
		b.Subscribe(event, sub)
	}
}

// InProcessSubscribers holds the in-process subscribers of an event bus
// module (inProcessSubscribers_ of AbstractEventBusModuleService).
type InProcessSubscribers struct {
	mu          sync.RWMutex
	subscribers map[string][]Subscriber
	wg          sync.WaitGroup
}

// SubscribeInProcess mirrors subscribe(event, subscriber, { inProcess: true }).
func (s *InProcessSubscribers) SubscribeInProcess(event string, sub Subscriber) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subscribers == nil {
		s.subscribers = map[string][]Subscriber{}
	}
	s.subscribers[event] = append(s.subscribers[event], sub)
}

// HasInProcessSubscribers reports whether any subscriber is registered.
func (s *InProcessSubscribers) HasInProcessSubscribers() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.subscribers) > 0
}

// RunInProcessSubscribers mirrors runInProcessSubscribers: the subscribers of
// the published events run without being waited for; their errors are logged.
func (s *InProcessSubscribers) RunInProcessSubscribers(logger *slog.Logger, events ...Event) {
	for _, ev := range events {
		s.mu.RLock()
		subs := append(append([]Subscriber{}, s.subscribers[ev.Name]...), s.subscribers["*"]...)
		s.mu.RUnlock()
		for _, sub := range subs {
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				if err := callInProcess(sub, ev); err != nil {
					logger.Error(fmt.Sprintf("An error occurred in an in-process subscriber of %s:", ev.Name))
					logger.Error(err.Error())
				}
			}()
		}
	}
}

func callInProcess(sub Subscriber, ev Event) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return sub(context.Background(), ev)
}

// WaitInProcess waits for the running in-process subscribers.
func (s *InProcessSubscribers) WaitInProcess() { s.wg.Wait() }
