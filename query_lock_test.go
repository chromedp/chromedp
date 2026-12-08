package chromedp

import "testing"

// TestSendKeysWhileAttributesChange runs SendKeys while the page changes the
// attributes of the element. The target rewrites the attributes under the lock
// of the node, so under -race the test fails when SendKeys reads them without
// the lock. JustMaris reported it in the discussion 1653, with this test.
func TestSendKeysWhileAttributesChange(t *testing.T) {
	t.Parallel()

	ctx, cancel := testAllocate(t, "")
	defer cancel()

	const page = `data:text/html,<input id="in"><script>
let i = 0;
setInterval(() => {
	const el = document.getElementById("in");
	el.setAttribute("data-a" + (i % 8), i);
	el.removeAttribute("data-a" + ((i + 4) % 8));
	i++;
}, 0);
</script>`
	if err := Do(ctx, Navigate(page)); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if err := Do(ctx, SendKeys(ID("in"), "x")); err != nil {
			t.Fatal(err)
		}
	}
}
