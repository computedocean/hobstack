// sse.js: a server stream (EventSource) that stays alive. The server sends a ping every 15 s as an event
// ({"type":"ping"}); if nothing comes for 45 s (a connection dead in silence: sleep, a frozen tab, a changed network)
// the stream is reopened. After any reconnect events may have been lost, so onResync() reloads what the page shows.
// Used by the project page (workspace.js) and the app-level stream (app.js, /api/events).

const STALE_MS = 45000;

// openStream: onEvent(ev) gets each parsed event except the pings; onResync() runs after a reconnect.
// Returns { close() }.
export function openStream(url, { onEvent, onResync }) {
  let es = null;
  let closed = false;
  let hadError = false;
  let lastEvent = Date.now();

  function connect() {
    es?.close();
    lastEvent = Date.now();
    es = new EventSource(url);
    es.onmessage = (msg) => {
      lastEvent = Date.now();
      let ev;
      try { ev = JSON.parse(msg.data); } catch { return; }
      if (!ev || ev.type === "ping") return;
      onEvent(ev);
    };
    es.onerror = () => { hadError = true; };
    es.onopen = () => {
      lastEvent = Date.now();
      // after a reconnect (a server restart, a subscriber removed by the server) the page reloads its state
      if (!hadError) return;
      hadError = false;
      onResync?.();
    };
  }

  // check: a stream silent for too long is dead; reopen it (onopen then does the resync)
  function check() {
    if (closed || Date.now() - lastEvent < STALE_MS) return;
    hadError = true;
    connect();
  }

  connect();
  const timer = setInterval(check, 10000);
  // timers run rarely in hidden tabs: also check when the tab comes back to the front / the network returns
  const onVisible = () => { if (document.visibilityState === "visible") check(); };
  document.addEventListener("visibilitychange", onVisible);
  window.addEventListener("online", check);

  return {
    close() {
      closed = true;
      es?.close();
      clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener("online", check);
    },
  };
}
