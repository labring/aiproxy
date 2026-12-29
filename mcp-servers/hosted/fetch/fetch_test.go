//nolint:testpackage
package fetch

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The text around the article is longer than the article itself, so the
// extraction has to find the article and leave the rest out.
const articlePage = `<!DOCTYPE html>
<html lang="en">
<head>
	<title>Streaming tool calls in practice</title>
	<meta name="description" content="How to forward tool calls as they arrive.">
</head>
<body>
	<nav>
		<a href="/">Home</a> <a href="/blog">Blog</a> <a href="/about">About</a>
		<a href="/pricing">Pricing</a> <a href="/docs">Documentation</a>
	</nav>
	<aside>
		<h3>Newsletter</h3>
		<p>Subscribe to the newsletter and get a short summary of every article in your mailbox every week, with links back to the full text on the site.</p>
	</aside>
	<main>
		<article>
			<h1>Streaming tool calls in practice</h1>
			<p>Clients work best when a tool call reaches them while the model is still producing it. Forward the fragments of every argument as they arrive instead of waiting for the response to end, and the client can prepare the call while the remaining tokens stream in. Buffers keyed by the index of the call keep the fragments in order, and the index of a call is stable for the whole response.</p>
			<h2>Joining the fragments</h2>
			<p>Join the fragments by index, parse the arguments only once the call ends with a finish reason, and answer with an error when a fragment arrives for an index that has already finished. The <a href="https://example.com/buffers">buffer guide</a> walks through the edge cases, among them calls that the model leaves unfinished and arguments that contain unbalanced quotes.</p>
		</article>
	</main>
	<footer>
		<p>© 2026 Example, Inc. All rights reserved. <a href="/privacy">Privacy</a> <a href="/terms">Terms</a> <a href="/contact">Contact</a></p>
	</footer>
</body>
</html>`

func TestExtractContentFromHTMLKeepsTheArticleAlone(t *testing.T) {
	t.Parallel()

	markdown := extractContentFromHTML(articlePage)

	// The heading that repeats the title of the page is dropped, as in the
	// reference implementation.
	require.Contains(t, markdown, "Clients work best when a tool call reaches them")
	require.Contains(t, markdown, "## Joining the fragments")
	require.Contains(t, markdown, "[buffer guide](https://example.com/buffers)")
	require.NotContains(t, markdown, "Subscribe to the newsletter")
	require.NotContains(t, markdown, "All rights reserved")
}

func TestExtractContentFromHTMLOfAPageWithoutAnArticle(t *testing.T) {
	t.Parallel()

	for name, page := range map[string]string{
		"empty":   "",
		"no body": `<!DOCTYPE html><html><head><title>Empty</title></head></html>`,
		"script only": `<!DOCTYPE html><html><head><title>Empty</title>` +
			`<script>window.data = {};</script></head><body></body></html>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t,
				"<error>Page failed to be simplified from HTML</error>",
				extractContentFromHTML(page),
			)
		})
	}
}
