# Weekly feedback prompt (short design)

## Intent
Once a week HobStack asks the user what is missing or what should be better, and turns the answer into a
GitHub issue on the public repo (config.UpdateRepo, vladutt/hobstack). HobStack is local with no server of its own,
so the only channel is GitHub: the app opens a prefilled "new issue" page and the user submits it there
(a GitHub account is needed; the app never holds a token).

## Approaches
- **Prefilled issue URL (picked):** `https://github.com/<repo>/issues/new?template=feedback.md&title=&body=`; the template
  (.github/ISSUE_TEMPLATE/feedback.md) sets the label feedback for anyone (a labels= parameter needs triage rights). No server,
  no token, the user sees exactly what is sent.
- A form that posts directly: needs a HobStack backend or a GitHub token in the app; neither fits a local tool.
- A plain link to Issues: loses the user's text and the context (version, OS).

## Design
- **When:** the first check after install sets the next date to now + 7 days (nothing shows on day one); the popup
  shows when the date has passed and asking is on. Send, Later, Esc and a click outside all move the date to
  now + 7 days. Kept in app.json (feedbackNext, feedbackAsk: nil = on), so it is per machine, not per browser.
- **Never over** the Claude setup page, the update window or the intro (it waits 5 s after the first route so the
  update window can come first, then checks); only once per page load; not before the intro was done.
- **Popup:** "What's missing in HobStack?", a textarea, Don't ask again · Later · Send on GitHub (off while empty).
  Send opens the prefilled issue in the system browser (window.open; the app window already sends other origins
  to the browser). Title = the first non-empty line (max 80 characters, "…"), "Feedback" when it has none;
  body = the text (max 4000 characters) + "---" + "HobStack v<version> · <OS>". Nothing else is sent.
- **Settings > General > Feedback:** "Ask for feedback every week" (toggle) and "Send feedback" (opens the same popup
  at any time).
- **API:** GET /api/feedback {due, ask, repo, version, os}; PUT /api/feedback {ask?, snooze?}; 503 without the app
  (tests without SetApp). The due rule is a pure function, tested; the URL builder is in feedback-logic.js, tested.

## Left to the builder
Copy, styles (reuse .upd-overlay / .upd-box), the exact place of the Settings rows.
