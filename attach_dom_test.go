package chromedp

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/chromedp/cdproto"
)

// pipeAllocator is an allocator that connects to a fake browser over a pipe.
type pipeAllocator struct {
	conn Transport
}

func (a *pipeAllocator) Allocate(ctx context.Context, opts ...BrowserOption) (*Browser, error) {
	return NewBrowserTransport(ctx, a.conn, opts...)
}

func (a *pipeAllocator) Wait() {}

func (a *pipeAllocator) Attaches() bool { return true }

// TestAttachWhileDOMEventsArrive attaches to a target that exists, while the
// DOM events of the document arrive. newTarget then walks the document on the
// goroutine of the caller, and the target handles the events on its own
// goroutine. Both use the nodes of the frame, so under -race the test fails
// when one of them reads the nodes without the lock of the frame. arthurdls
// reported it in the discussion 1649, with this fake browser.
func TestAttachWhileDOMEventsArrive(t *testing.T) {
	t.Parallel()

	cmdR, cmdW := io.Pipe() // the commands, which chromedp writes
	resR, resW := io.Pipe() // the replies and the events, which the fake writes
	t.Cleanup(func() {
		cmdW.Close()
		resW.Close()
	})

	// A document with many nodes, so that the walk takes some time.
	var doc strings.Builder
	doc.WriteString(`{"root":{"nodeId":1,"children":[`)
	for i := range 10000 {
		if i > 0 {
			doc.WriteByte(',')
		}
		fmt.Fprintf(&doc, `{"nodeId":%d}`, i+2)
	}
	doc.WriteString(`]}}`)

	// The fake reads the commands and writes the frames on two goroutines.
	// io.Pipe has no buffer, so a fake that wrote the events on the goroutine
	// that reads could block, while chromedp blocks on the write of its next
	// command. A real browser reads its commands on their own.
	frames := make(chan string, 1024)
	go func() {
		for f := range frames {
			if _, err := io.WriteString(resW, f); err != nil {
				return
			}
		}
	}()
	go func() {
		defer close(frames)
		commands := NewPipeConn(cmdR, resW)
		for {
			var msg cdproto.Message
			if err := commands.Read(context.Background(), &msg); err != nil {
				return
			}
			result := `{}`
			switch msg.Method {
			case "Target.attachToTarget":
				result = `{"sessionId":"session"}`
			case "Runtime.evaluate":
				result = `{"result":{"type":"boolean","value":true}}`
			case "Page.getFrameTree":
				result = `{"frameTree":{"frame":{"id":"frame"}}}`
			case "DOM.getDocument":
				result = doc.String()
			}
			session := ""
			if msg.SessionID != "" {
				session = fmt.Sprintf(`"sessionId":%q,`, msg.SessionID)
			}
			// The frames are written by hand, because PipeConn.Write leaves
			// out an empty result, and Chrome always sends one.
			frames <- fmt.Sprintf("{%s\"id\":%d,\"result\":%s}\x00", session, msg.ID, result)
			if msg.Method == "DOM.getDocument" {
				for range 100 {
					frames <- fmt.Sprintf("{%s\"method\":\"DOM.childNodeCountUpdated\",\"params\":{\"nodeId\":1,\"childNodeCount\":10000}}\x00", session)
				}
			}
		}
	}()

	allocCtx, cancelAlloc := NewAllocatorContext(t.Context(), &pipeAllocator{conn: NewPipeConn(resR, cmdW)})
	defer cancelAlloc()
	ctx, cancel := NewContext(allocCtx, WithTargetID("page"), WithDetachOnCancel())
	defer cancel()
	if _, err := Run(ctx, Evaluate[bool](`document.visibilityState === "visible"`)); err != nil {
		t.Fatal(err)
	}
}
