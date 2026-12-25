package chromedp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	jsonv2 "github.com/chromedp/cdproto/cdp/jsonv2"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
)

// WithChildTargets makes the context call fn for each child target of its tab,
// before Chrome runs the child. A child target is an iframe from another site
// (a cross-site iframe) or a worker. Chrome runs it apart from the page, so a
// setting of the tab, such as [emulation.SetUserAgentOverride], does not reach
// it.
//
// Chrome pauses each new child. chromedp then calls fn with the target of the
// child, and releases the child when fn returns. So the first script of the
// child sees the settings that fn made. fn sends its commands with [cdp.Call],
// for example:
//
//	ctx, cancel := chromedp.NewContext(ctx, chromedp.WithChildTargets(
//		func(ctx context.Context, t *chromedp.Target, info *target.Info) error {
//			if info.Type != "iframe" {
//				return nil
//			}
//			_, err := cdp.Call(ctx, t, emulation.SetUserAgentOverride,
//				emulation.SetUserAgentOverrideParams{UserAgent: "my-agent"})
//			return err
//		}))
//
// chromedp also calls fn for the children of each child, such as a worker of a
// cross-site iframe. It does not call fn for a popup, which is a tab of its own.
//
// These rules hold for fn:
//
//   - fn must return. The child stays paused until then, and the page can wait
//     for it.
//   - fn must not wait for a script in a paused iframe. Chrome answers
//     [runtime.Evaluate] there only after the release. It answers the commands
//     that change a setting, enable a domain or add a script for new documents.
//   - Each call of fn has its own goroutine, so calls can run at the same time.
//   - When fn returns an error, chromedp releases the child too, and gives the
//     error to the func that [WithErrorf] set for the browser.
//
// The field Type of info tells an "iframe" from a "worker". The field URL is
// empty for an iframe that is paused, because its document did not commit yet.
// Chrome sends the request for that document with the settings of the parent, so
// fn cannot change that request. The settings stay when the iframe moves to
// another site that is not the site of its parent, and chromedp does not call
// fn again. Chrome can ignore a setting for a worker. For example, a worker
// keeps the User-Agent of the page or the iframe that started it.
//
// The context that fn gets ends when the child goes away or when the context of
// the tab ends. Until then, a program can use t after fn returned, for example
// to read events with [cdp.Events]. fn must call cdp.Events before it returns,
// so that the program gets the first events. t enables no domain by itself, and
// it does not follow the document of the child. So a query action such as
// [Click] does not work on t. For these actions, attach a context with
// [WithTargetID].
//
// When the context attaches to a tab that runs already, chromedp also calls fn
// for the children that the tab has. These children are not paused.
//
// headless-shell runs a cross-site iframe in the process of the tab, so the
// iframe is no child there, and the settings of the tab reach it.
//
// If the option is given more than once, the last one counts. A child context
// does not inherit it.
func WithChildTargets(fn func(ctx context.Context, t *Target, info *target.Info) error) ContextOption {
	return func(c *Context) { c.childFn = fn }
}

// childStarter returns the func that the browser calls for each new child of a
// target. ctx is the context that the target runs with. The func does not block,
// because the browser calls it on the goroutine that routes the messages.
func childStarter(ctx context.Context, fn func(ctx context.Context, t *Target, info *target.Info) error) func(*Target, *target.Info) {
	return func(t *Target, info *target.Info) {
		ctx, cancel := context.WithCancel(ctx)
		go t.run(ctx)
		go func() {
			defer cancel()
			select {
			case <-ctx.Done():
			case <-t.browser.LostConnection:
			case <-t.detached:
			}
		}()
		go t.prepareChild(ctx, info, fn)
	}
}

// prepareChild calls fn for a paused child target, and then releases the child.
func (t *Target) prepareChild(ctx context.Context, info *target.Info, fn func(ctx context.Context, t *Target, info *target.Info) error) {
	report := func(err error) {
		// A child can go away at any time, for example when the page removes
		// the iframe. That is not an error of the program.
		if err == nil || ctx.Err() != nil || errors.Is(err, ErrTargetDetached) {
			return
		}
		t.errf("preparing the child target %s of the type %s: %v", t.TargetID, info.Type, err)
	}
	// Release the child also when fn ends its goroutine, as testing.T.Fatal
	// does. A child that stays paused can block the page for ever.
	defer func() {
		_, err := cdp.Call(ctx, t, runtime.RunIfWaitingForDebugger, cdp.Empty{})
		if err != nil {
			err = fmt.Errorf("releasing the target: %w", err)
		}
		report(err)
	}()
	// Pause the children of the child too.
	if _, err := cdp.Call(ctx, t, target.SetAutoAttach, autoAttachParams(true)); err != nil && !isMethodNotFound(err) {
		report(fmt.Errorf("attaching to its children: %w", err))
	}
	report(fn(ctx, t, info))
}

// childSet holds the sessions of the live children of a tab, at every depth. A
// nil childSet is empty.
type childSet struct {
	mu       sync.Mutex
	sessions map[target.SessionID]struct{}
	leaving  bool
}

// add adds a session. It returns false when the program leaves the tab.
func (s *childSet) add(id target.SessionID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[id] = struct{}{}
	return !s.leaving
}

func (s *childSet) remove(id target.SessionID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
}

// leave makes add return false from now on.
func (s *childSet) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leaving = true
}

func (s *childSet) isLeaving() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leaving
}

// except returns the sessions that are not in done.
func (s *childSet) except(done map[target.SessionID]bool) []target.SessionID {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []target.SessionID
	for id := range s.sessions {
		if !done[id] {
			ids = append(ids, id)
		}
	}
	return ids
}

// releaseChildren releases every child of a tab that stays open after the
// program leaves it. When another client is attached to the tab, Chrome does not
// release a paused child at the end of this session.
//
// A child can be on its way when the program leaves. Chrome sends its attach
// before the reply to Target.setAutoAttach, so releaseChildren waits for that
// reply on the tab and on each child, and then looks for new children.
func (t *Target) releaseChildren(ctx context.Context) error {
	if t.children == nil {
		return nil
	}
	t.children.leave()
	if err := t.browser.callSession(ctx, t.SessionID, target.SetAutoAttach.Method, autoAttachParams(false)); err != nil {
		if errors.Is(err, ErrTargetDetached) {
			return nil // The tab is closed, and its children with it.
		}
		return err
	}
	done := make(map[target.SessionID]bool)
	for {
		ids := t.children.except(done)
		if len(ids) == 0 {
			return nil
		}
		errs := make([]error, len(ids))
		var wg sync.WaitGroup
		for i, id := range ids {
			done[id] = true
			wg.Go(func() { errs[i] = t.browser.releaseSession(ctx, id) })
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			return err
		}
	}
}

// releaseSession releases the child target of the session, and stops the pause
// of its children.
func (b *Browser) releaseSession(ctx context.Context, id target.SessionID) error {
	err := b.callSession(ctx, id, target.SetAutoAttach.Method, autoAttachParams(false))
	if err != nil && !isMethodNotFound(err) && !errors.Is(err, ErrTargetDetached) {
		return err
	}
	err = b.callSession(ctx, id, runtime.RunIfWaitingForDebugger.Method, nil)
	if errors.Is(err, ErrTargetDetached) {
		return nil // The child went away.
	}
	return err
}

// sessionReply waits for the reply to a command of callSession.
type sessionReply struct {
	session target.SessionID
	ch      chan error
}

// callSession sends a command to a session whose [Target] reads no messages any
// more, because its context ended. The routing loop of the browser gives the
// reply. So when callSession returns, the loop has handled every message that
// came before the reply.
func (b *Browser) callSession(ctx context.Context, id target.SessionID, method string, params any) error {
	cmd := &cdproto.Message{
		ID:        atomic.AddInt64(&b.next, 1),
		SessionID: id,
		Method:    cdproto.MethodType(method),
	}
	if params != nil {
		buf, err := jsonv2.Marshal(params, DefaultMarshalOptions)
		if err != nil {
			return err
		}
		cmd.Params = buf
	}

	reply := sessionReply{session: id, ch: make(chan error, 1)}
	b.repliesMu.Lock()
	if b.replies == nil {
		b.replies = make(map[int64]sessionReply)
	}
	b.replies[cmd.ID] = reply
	b.repliesMu.Unlock()
	defer func() {
		b.repliesMu.Lock()
		defer b.repliesMu.Unlock()
		delete(b.replies, cmd.ID)
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.LostConnection:
		return b.lostError(ctx)
	case b.cmdQueue <- cmd:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.LostConnection:
		return b.lostError(ctx)
	case err := <-reply.ch:
		return err
	}
}

// takeReply gives msg to the call of callSession that waits for it. It reports
// whether there is one.
func (b *Browser) takeReply(msg *cdproto.Message) bool {
	if msg.ID == 0 {
		return false
	}
	b.repliesMu.Lock()
	defer b.repliesMu.Unlock()
	reply, ok := b.replies[msg.ID]
	if !ok {
		return false
	}
	delete(b.replies, msg.ID)
	switch {
	case msg.Error == nil:
		reply.ch <- nil
	case msg.SessionID == "":
		reply.ch <- fmt.Errorf("%w: %w", ErrTargetDetached, msg.Error)
	default:
		reply.ch <- msg.Error
	}
	return true
}

// endReplies ends the calls of callSession to a session that is detached.
func (b *Browser) endReplies(id target.SessionID) {
	b.repliesMu.Lock()
	defer b.repliesMu.Unlock()
	for cmdID, reply := range b.replies {
		if reply.session == id {
			delete(b.replies, cmdID)
			reply.ch <- ErrTargetDetached
		}
	}
}

// autoAttachParams returns the parameters that make Chrome attach to the
// children of a target. With pause, Chrome also pauses each new child.
func autoAttachParams(pause bool) target.SetAutoAttachParams {
	return target.SetAutoAttachParams{
		AutoAttach:             true,
		WaitForDebuggerOnStart: pause,
		Flatten:                ptr(true),
	}
}

// isMethodNotFound reports whether err says that the target does not have the
// command. Some types of targets have no children.
func isMethodNotFound(err error) bool {
	const methodNotFound = -32601 // the code of JSON-RPC
	var cerr *cdproto.Error
	return errors.As(err, &cerr) && cerr.Code == methodNotFound
}

// routeChild handles an event of the parent session that starts or ends a child
// target. The routing loop of the browser calls it before it routes the event to
// the parent. So the child is in b.pages before the browser reads the first
// message of the child, and the detach comes after the last one.
func (b *Browser) routeChild(ctx context.Context, parent *Target, msg *cdproto.Message) {
	switch string(msg.Method) {
	case target.AttachedToTarget.Method:
		if parent.startChild == nil {
			return
		}
	case target.DetachedFromTarget.Method:
	default:
		return
	}
	ev, err := cdproto.UnmarshalMessage(msg, DefaultUnmarshalOptions)
	if err != nil {
		b.errf("could not unmarshal event: %v", err)
		return
	}
	switch ev := ev.(type) {
	case *target.EventAttachedToTarget:
		child := b.makeTarget(ev.TargetInfo.TargetID, ev.SessionID)
		child.parent = parent.SessionID
		child.isChild = true
		child.isWorker = strings.Contains(ev.TargetInfo.Type, "worker")
		child.startChild = parent.startChild
		child.children = parent.children
		b.pages[child.SessionID] = child
		if child.children.add(child.SessionID) {
			child.startChild(child, ev.TargetInfo)
		}
		// Otherwise the program leaves the tab, and releaseChildren releases
		// the child.
	case *target.EventDetachedFromTarget:
		// Without WithChildTargets, the child is not in b.pages.
		b.detachPage(ctx, ev.SessionID)
	}
}

// detachPage tells the target of the session, and the targets of its children,
// that they are detached, after their last routed message. It reports whether
// the session has a target. Only the routing loop of the browser calls it.
func (b *Browser) detachPage(ctx context.Context, id target.SessionID) bool {
	page, ok := b.pages[id]
	if !ok {
		return false
	}
	delete(b.pages, id)
	b.endReplies(id)
	if page.isChild {
		page.children.remove(id)
	}
	for childID, child := range b.pages {
		if child.parent == id {
			b.detachPage(ctx, childID)
		}
	}
	// The target ends the commands that wait for a reply that never comes.
	select {
	case <-ctx.Done():
	case page.messageQueue <- detachedMessage:
	}
	return true
}
