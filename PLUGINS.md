# Plugin Development Guide

This document defines the directory structure, manifest contract, host API (`cdx`), and design rules for `cdx` plugins.

---

## 1. Directory Layout

Every plugin lives in its own directory (either inside `plugins/<id>` in the repository for default plugins, or packaged as a `.zip` archive for installation into `~/.local/share/cdx/plugins/<id>`):

```text
<plugin-id>/
  manifest.json      # Required: plugin identity and entry script
  main.js            # Required: Goja JS entry script defining setup(cdx)
  web/               # Optional: frontend source and built page panels
    src/panel.jsx    # Optional: page panel source (React or plain JS)
    dist/panel.js    # Built ESM page module served by the Web UI
```

---

## 2. `manifest.json` Specification

```json
{
  "id": "my-plugin",
  "name": "My Plugin",
  "version": "1.0.0",
  "min_cdx_version": "0.2.0",
  "description": "Short description of what this plugin does",
  "author": "your-name",
  "homepage": "https://example.com/my-plugin",
  "entry": "main.js",
  "order": 50
}
```

### Field Rules
* `id`: lowercase Latin letters, digits, dots, dashes, or underscores (`^[a-z0-9][a-z0-9._-]{0,63}$`).
* `version`: semantic version `MAJOR.MINOR.PATCH`.
* `min_cdx_version` (optional): minimum compatible `cdx` version checked before `.zip` installation.
* `entry`: relative path to the JavaScript entry file inside the plugin directory (default: `"main.js"`).
* `order` (optional): load priority in three bands. `0`-`99` is vital, `100`-`999` built-in, `1000` and above external. `i18n` uses `0`, the built-in plugins use `100`-`999`, and an external plugin with a value below `1000` is shifted by `1000` (for example `101` becomes `1101`). A missing or zero `order` becomes `5000` for a user-installed plugin. The shift applies when the user and system plugin directories are separate; a single custom directory keeps the manifest values. The value also sets the default web panel position, and an explicit `order` passed to `cdx.ui.register` goes through the same shift, so an external panel stays after the built-in pages.

---

## 3. JavaScript Entry & `setup(cdx)`

When the daemon starts or loads a plugin, it creates an isolated `goja` VM, binds the global `cdx` object, executes the entry script, and calls `setup(cdx)`:

```js
function setup(cdx) {
  cdx.log.info("Initializing plugin " + cdx.id);
}
```

`setup(cdx)` runs once and must be synchronous. Start background work with an async function and catch its errors:

```js
(async function () {
  try {
    const status = await cdx.mcp.status("server");
    cdx.storage.set("status", status);
  } catch (e) {
    cdx.log.error("status refresh failed: " + e);
  }
})();
```

### Async handlers and blocking calls

A handler may be synchronous or `async`. When a plugin function returns a promise, the core waits for it on the caller side, outside the plugin VM, so other routes, hooks, and tool calls keep running while the handler waits.

* Blocking host calls return promises: `cdx.sys.fetch`, `cdx.sys.exec`, `cdx.questions.ask`, `cdx.agents.run`/`runMany`, `cdx.mcp.connect`/`call`/`listTools`/`listResources`/`readResource`/`close`, and `cdx.tools.call`. Await them.
* Local calls stay synchronous: `cdx.storage`, `cdx.secrets`, `cdx.log`, `cdx.bus`, `cdx.hooks`, `cdx.sys.readFile`/`writeFile`/`stat`/`readDir`/`random`/`env`, registration APIs, and `cdx.after`.
* `await cdx.yield()` returns control to the plugin event loop; use it to split a long CPU loop. `await cdx.sleep(ms)` waits without blocking the VM.
* The core bounds concurrent external calls (64) and shell processes (8). A call that finds every slot busy waits for one instead of failing.
* A synchronous CPU-bound section still blocks the VM. `async` does not make it parallel; true parallel JS would need a separate VM, which cdx does not provide.
* Async handlers may run interleaved at `await` points. Keep shared state in `cdx.storage` when the order matters.
* The core logs unhandled promise rejections. Use `try/catch` or `.catch`.

```js
cdx.tools.register(spec, async function (args) {
  const res = await cdx.sys.fetch(url);
  const out = await cdx.sys.exec(command);
  return out.stdout;
});
```

---

## 4. The `cdx` Host API

### 4.1. Identity & Live Reference
* `cdx.id` (string) - the plugin's ID from `manifest.json`.
* `cdx.dir` (string) - absolute path to the plugin's directory on disk.
* `cdx.workdir()` (string) - the active session working directory. Tool handlers should resolve relative paths and the default shell directory against it.
* `cdx.after(ms, fn)` - runs a callback after a delay; the callback may be async.
* `cdx.yield()` - returns a promise resolved on the next event-loop turn; await it to split long work.
* `cdx.sleep(ms)` - returns a promise resolved after the delay; await it without blocking the VM.
* `cdx.apiDoc()` (string) - returns the live Markdown Plugin API Reference generated directly from the Go host definitions.

### 4.2. Logging (`cdx.log`)
Messages are automatically prefixed with `[Plugin:<id>]`:
* `cdx.log.debug(msg)`
* `cdx.log.info(msg)`
* `cdx.log.warn(msg)`
* `cdx.log.error(msg)`

### 4.3. Plain Storage (`cdx.storage`)
Isolated per-plugin JSON bucket (`plugin_storage:<id>`) in `cdx.db`:
* `cdx.storage.get(key)` -> returns decoded JSON value or `null`.
* `cdx.storage.set(key, value)` -> stores any JSON-serializable value.
* `cdx.storage.delete(key)` -> deletes a key.
* `cdx.storage.keys()` -> returns sorted array of keys.
* `cdx.storage.list()` -> returns map of all `key -> value` pairs.

### 4.4. Encrypted Secrets (`cdx.secrets`)
Isolated per-plugin **AES-256-GCM** encrypted bucket (`plugin_secrets:<id>`) in `cdx.db` with AAD binding:
* `cdx.secrets.get(key)` -> decrypts and returns string secret or `null`.
* `cdx.secrets.set(key, plaintext)` -> encrypts and stores secret (empty string deletes the key).
* `cdx.secrets.delete(key)` -> removes secret.
* `cdx.secrets.has(key)` -> returns `true` if set without exposing plaintext.
* `cdx.secrets.keys()` -> returns sorted list of secret key names.
* `cdx.secrets.masked()` -> returns `{ "<key>": { "has_value": true } }` safe for UI responses.

### 4.5. LLM Tools (`cdx.tools`)
* `cdx.tools.register(spec, handler)`:
  ```js
  cdx.tools.register({
    name: "read_note",
    description: "Read a user note by title",
    permission: "read", // "read" | "edit" | "dangerous"
    input_schema: {
      type: "object",
      properties: {
        title: { type: "string", description: "Note title" }
      },
      required: ["title"]
    }
  }, async function(args) {
    return { content: await cdx.sys.readFile(notePath(args.title)) };
  });
  ```

  The handler may be sync or async. It shares the plugin VM with every other handler, so keep shared state in `cdx.storage`/`cdx.secrets` and resolve relative filesystem paths against `cdx.workdir()`.
* `cdx.tools.remove(name)` -> removes a registered tool by name and returns whether it existed. Use it when a dynamic catalog changes.
* `cdx.tools.list()` -> returns all registered tool specifications.
* `cdx.tools.call(name, args, opts)` -> runs a registered tool through the core pipeline:
  the `tool:before_call` hook, the approval question, the handler, and `tool:after_call`.
  Returns a promise for `{ output, error }`, where `output` is the formatted text the model would see and
  `error` carries a denial or a handler failure. Await it. `opts` may set `session_id`,
  `root_session_id`, `workdir`, and `depth`; without a session the call is attributed to
  `plugin:<id>`. Use it when a tool must run outside the turn loop, for example when serving
  tools to another agent.

### 4.6. LLM Providers (`cdx.providers`)
* `cdx.providers.register({ listModels, complete })`:
  * `listModels()`: returns array of `{ id, name, provider, default, context_window }`. The core uses the model marked `default: true` when the request names none; without such a model it reports that no model is selected.
  * `complete(req, emit)`: executes a completion turn for `req.model`, calling `emit({ type: "text"|"reasoning", delta: "..." })` for live streaming and returning `{ content, reasoning, tool_calls, usage }`. It may be `async` and await `cdx.sys.fetch`; the core waits for the returned promise while the VM keeps serving other work.

### 4.7. Lifecycle Hooks (`cdx.hooks`)
* `cdx.hooks.on(hookName, priority, handler)`:
  * `session:before_turn`: inspect or mutate `{ session_id, workdir, model, preset, max_steps, system_prompt, summary, messages, tools }`; `max_steps` is `0` when the turn runs without a step limit.
  * `tool:before_call`: inspect or mutate `{ session_id, root_session_id, depth, workdir, tool, permission, arguments }`, or `throw new Error(...)` to block tool execution. Set `payload.ask` to a [question envelope](#413-client-questions-cdxquestions) to ask the client without holding the plugin VM; the core asks and then runs `tool:decided`.
  * `tool:decided`: receives `{ session_id, root_session_id, depth, workdir, tool, permission, arguments, choice, text, cancelled, tag }` after the client answers. Key `session` grants by `root_session_id` so they cover delegated turns. Act only when `tag` matches the question your plugin asked, then return `allowed: true` to run the tool; otherwise the core reports `error` (or a default message) to the model. Persist `once`, `session`, `daemon`, and `always` grants here. Without a deciding hook an asked tool call is denied.
  * `tool:after_call`: inspect or mutate `{ session_id, workdir, tool, arguments, output }`.

### 4.8. Event & RPC Bus (`cdx.bus`)
* `cdx.bus.publish(topic, payload)`
* `cdx.bus.subscribe(topic, handler)`
* `cdx.bus.handle(topic, responder)`
* `cdx.bus.request(topic, payload)`

Client questions do not use the bus: call `cdx.questions.ask` instead. The old `client:prompt_user` topic is removed.

The core publishes these plugin lifecycle events:

* `plugin:enabled` - a plugin started after an enable action.
* `plugin:disabled` - a running plugin stopped after a disable action, or before it is removed.
* `plugin:removed` - the plugin directory was deleted.
* `plugin:installed` - a `.zip` plugin was installed and started.
* `plugins:reloaded` - every plugin was restarted by a reload.

The payload carries `id`, `name`, `version`, `description`, `source_url`, `scope`, `order`, `dir`, `enabled`, and `status`. `plugin:removed` carries `id`, `dir`, and `scope`. Initial startup loads emit nothing. Delivery is synchronous, so a handler must be short and must not call back into the plugin that is changing.

### 4.9. Core HTTP Router & Gin Middleware (`cdx.http`)
* `cdx.http.get|post|put|delete|patch(path, handler)`
* `cdx.http.group(prefix)` -> returns a scoped router group.
* `cdx.http.use([prefix], middlewareFn)` -> registers Gin middleware supporting `ctx.next()`, `ctx.abortWithJSON(code, obj)`, `ctx.set(k, v)`, `ctx.get(k)`.
* `cdx.http.static(urlPrefix, relativeDir)` -> mounts static files from the plugin directory.

Handlers receive a context object with:

* `ctx.method`, `ctx.path`, `ctx.host()` - request line and the `Host` header;
* `ctx.param(name)`, `ctx.query(name)`, `ctx.getHeader(name)`;
* `ctx.header(name, value)`, `ctx.status(code)`, `ctx.string(code, text)`, `ctx.html(code, html)`, `ctx.json(code, value)`;
* `ctx.bindJSON()` -> parsed request body;
* `ctx.abortWithJSON(code, value)` - stop the chain with a JSON response;
* `ctx.next()` - continue to the next handler;
* `ctx.set(key, value)` / `ctx.get(key)` - per-request values shared between middleware and handlers.

Keep state-changing and data endpoints under `/api`: the `auth` plugin guards that prefix with its token middleware, while other prefixes are public.

### 4.10. Web UI Integration (`cdx.ui`)

The Web UI has three panel levels. Prefer the simplest one that fits the plugin.

**1. Declarative JSON Schema settings**

```js
cdx.ui.register({
  title: "My Plugin",
  description: "Settings for My Plugin",
  order: 50,
  schema: {
    type: "object",
    properties: {
      api_key: { type: "string", title: "API Key", format: "secret" },
      enabled: { type: "boolean", title: "Enabled", default: true }
    }
  }
});
```

`cdx.settings.register(schema)` and `cdx.settings.save(values)` are the low-level equivalents when the plugin already calls them directly. The Web UI renders the form, applies defaults, validates the values, and stores non-secret fields in the plugin's plain storage and `format: "secret"` fields in its encrypted storage. The default settings endpoint is:

```text
GET  /api/core/plugins/<id>/settings
POST /api/core/plugins/<id>/settings
```

To keep an existing plugin-owned endpoint, add `config_url`:

```js
cdx.ui.register({
  title: "My Plugin",
  order: 50,
  config_url: "/api/plugins/my-plugin/config",
  schema: { ... }
});
```

**2. Custom page panel**

A page panel is a built ESM module mounted into an isolated shadow-root container:

```js
cdx.http.static("/ui/my-plugin", "./web");
cdx.ui.register({
  title: "My Plugin",
  description: "Custom interactive workspace",
  order: 50,
  entry: "/ui/my-plugin/dist/panel.js",
  ui_api: 1,
  styles: ["/ui/my-plugin/dist/panel.css"]
});
```

The module must export `mount(container, api)` and may return a cleanup function:

```js
export function mount(container, api) {
  return api.render(<App api={api} />);
}
```

`api` provides:

* `plugin` - the plugin's UI descriptor.
* `t(key, vars)` - resolves a translation key through the merged catalog, replaces `{name}` placeholders from `vars`, and returns the key when it is missing.
* `locale` - the selected interface language.
* `toast(message, ok)` - shell toast.
* `confirm(title, message)` - promise-based confirmation dialog.
* `fetchJSON(url, options)` and `postJSON(url, body)` - fetch helpers.
* `addStyles(css)` - append a style tag to the panel's shadow root.
* `render(element)` - recommended React entry point. It creates a root inside the shadow root and wraps the tree in an error boundary.

The container is a `ShadowRoot`, so panel CSS does not leak into the shell. The shell injects its base stylesheet and the descriptors from `styles` before mounting the panel. Use `api.render` for React panels so render failures stay inside the panel instead of breaking the dashboard.

The injected stylesheet covers the dashboard form classes: `.panel`, `.form-stack`, `.grid-2`, `.grid-3`, `label`, `.field-title`, `.field-hint`, `.btn`, `.btn-primary`, `.badge`, and the input, select, and textarea controls. Text fields take the full width of their label and textareas do not resize, so a panel with these classes lines up with the rest of the dashboard.

Every field is **title, control, hint**, in that order:

1. a title above the control; wrap it in `<span className="field-title">` when it needs a question-mark hint;
2. the control itself;
3. an optional hint in `<span className="field-hint">` below it.

A checkbox is a field too and follows the same order. Give it a title and a hint like any other control, and put the box in a `.check-field` of input height with a short caption inside, so it lines up with the text fields:

```jsx
<label>
  <span className="field-title">Use by default</span>
  <span className="check-field">
    <input type="checkbox" checked={form.default} onChange={handleDefault} />
    <span>Enabled</span>
  </span>
  <span className="field-hint">One model is the default for the whole program.</span>
</label>
```

Keep the caption inside the box short (`Enabled`); the explanation goes in the hint, or behind a question mark when it is long. A list of checkboxes uses `.checkbox-row`, which keeps the checkbox and its caption on one line. For anything else, pass CSS to `api.addStyles(css)`; it appends a style tag to the panel shadow root and returns a cleanup function.

React page panels use the shell-provided React runtime. The import map exposes `react`, `react/jsx-runtime`, `react-dom`, and `react-dom/client`; keep those imports external when building:

```js
// vite.config.js
export default defineConfig({
  build: {
    lib: { entry: "src/panel.jsx", formats: ["es"] },
    rollupOptions: {
      external: ["react", "react-dom", "react-dom/client", "react/jsx-runtime"]
    }
  }
});
```

`ui_api` is the page-panel contract version. The current version is `1`. The Web UI refuses a panel whose `ui_api` is newer than it understands.

**3. Shell slots**

Not available yet. Page panels are the extension point for custom UI in the current version.

The legacy `window.CDXPluginPanels` registry is not used. New page panels are ESM modules and do not need a build step if they use plain DOM or React without JSX.

### 4.11. Plugin Lifecycle Management (`cdx.plugins`)
* `cdx.plugins.list()`
* `cdx.plugins.installZip(url)`
* `cdx.plugins.setEnabled(id, enabled)`
* `cdx.plugins.remove(id)`

### 4.12. System Capabilities (`cdx.sys`)
* `cdx.sys.readFile(path)` / `cdx.sys.writeFile(path, content)` / `cdx.sys.stat(path)` / `cdx.sys.readDir(path)` - synchronous local file I/O
* `cdx.sys.random(n)` - returns `n` cryptographically random bytes as a hex string (1-64), for tokens and nonces
* `cdx.sys.env(name)` - returns the value of an environment variable of the daemon process
* `cdx.sys.exec(command, workdir, timeoutMS)` - returns a promise for `{ stdout, stderr, exit_code }`; await it
* `cdx.sys.fetch(url, options, onLineCallback)` - returns a promise for `{ status, ok, headers, body }`; without `onLineCallback` the whole body is in `body`, with it the body is streamed line by line to the callback on the plugin VM and `body` stays empty

### 4.13. Client Questions (`cdx.questions`)
* `cdx.questions.ask(question)` -> promise for `{ choice, text, cancelled, reason }`.
  * The core routes the question to the client of the running turn and waits for the answer. Without an interactive client the answer is cancelled with a reason. Await the promise from an async handler or hook.
  * `question` is an envelope: `kind` (rendering hint such as `model` or `permission`), `title` (required), `body`, `details` (`[{ label, value }]`), `options` (`[{ id, label, description }]`), `default` (an option id), `text` (allow a free-text answer), and `tag` (asker identity: the host stamps it for `cdx.questions.ask`, a hook sets it for its own questions).
  * The host sets `source` to `plugin:<id>`; a plugin cannot claim to be the core.
  * When options are present the client resolves a default (the given one, otherwise the first option), so Enter accepts it. An unrecognized answer repeats the question until it matches an option or the free text; `y`/`n` work in any case. Free text without an option cancels on an empty line, and non-interactive clients answer `cancelled` without showing the question.
  * Validation rejects an empty title, duplicate option ids, a default that is not an option, more than 20 options or details, and a question with neither options nor free text.

### 4.14. Subagents (`cdx.agents`)
* `cdx.agents.run({ prompt, preset?, model?, max_steps? })` -> promise for `{ session_id, content, steps, stopped_reason, usage }`.
  * Runs a delegated turn in a fresh child session and waits for its result. The child does not see the current conversation, so `prompt` must be a self-contained brief: goal, relevant files, constraints, and the expected result.
  * The child shares the working directory and tools, inherits the parent's preset and model unless overridden, and never becomes the active session for the directory.
  * Depth is capped at `1`: a child cannot start another child. Stateless runs (`--no-session`) cannot delegate.
* `cdx.agents.runMany({ prompts, preset?, model?, max_steps? })` -> promise for `{ results: [...] }`.
  * Runs up to `8` independent child turns in parallel and returns their results in the input order. Each result has the same fields as `run`, plus `error` for a failed child.
  * The default `subagent` tool uses this with its `tasks` array; a single `prompt` stays one child. Separate tool calls remain sequential, so use `tasks` for real parallelism.

### 4.15. MCP Servers (`cdx.mcp`)

`cdx.mcp` connects to [Model Context Protocol](https://modelcontextprotocol.io) servers and exposes their tools. A connection opened by the plugin is shared by all of its handlers, and the plugin closes it when it is unloaded. The blocking calls return promises; await them from an async handler.

* `cdx.mcp.connect(config)` -> `{ id, connected, revision, server, tools }`:
  * `id` - server id, required; also the key of the shared connection.
  * `transport` - `"stdio"` (default) or `"http"`.
  * stdio: `command`, optional `args`, `env`, `cwd`. The server starts lazily in `cwd`, which defaults to the active session working directory; the same directory is advertised as an MCP root.
  * http: `url`, optional `headers`. Streamable HTTP is used, with a fallback to the deprecated HTTP+SSE transport.
  * `protocol` - `"auto"` (default) or a fixed revision such as `"2026-07-28"` or `"2025-06-18"`.
  * `timeout_ms` - per-request timeout, default `120000`.
  * Connecting an id that is already live returns the same connection.
* `cdx.mcp.call(server, tool, arguments)` -> `{ content, structuredContent, isError }`; protocol errors are thrown as JS exceptions, and `isError` stays in the result for the caller to map.
* `cdx.mcp.listTools(server)` -> the tool catalog of a connected server.
* `cdx.mcp.listResources(server)` -> the resource catalog of a connected server.
* `cdx.mcp.readResource(server, uri)` -> `{ contents }` where each entry has `uri`, `mimeType`, and `text` or `blob`.
* `cdx.mcp.status(server)` -> `{ id, connected, revision, server }`.
* `cdx.mcp.servers()` -> ids connected for this plugin.
* `cdx.mcp.close(server)` -> closes one connection and returns whether it existed.

The core answers the server requests a connection needs: `roots/list` returns the turn working directory, and `elicitation/create` is asked through `cdx.questions` (one question per requested field). Servers are dual-era: revision `2026-07-28` uses per-request metadata and `server/discover`, older servers keep the `initialize` handshake.

### 4.16. Background Tasks (`cdx.tasks`)
A background turn outlives the call that started it: it is meant for a plugin that serves another
agent and cannot hold a request open for minutes.
* `cdx.tasks.start({ prompt, workdir, preset, model, max_steps, timeout_s, allowed_tools, owner })`
  -> `{ task_id, session_id }`. The turn runs in a new session of kind `task` with `origin` set to
  `owner`; `allowed_tools` limits the tools offered to it, and the step limit is forced to `stop`.
  Without a model the call throws.
* `cdx.tasks.get(id)` -> `{ found, task_id, session_id, status, result, stopped_reason, error, question }`,
  where `status` is `running`, `needs_input`, `finished`, `failed`, or `cancelled`, and `question`
  is `{ id, kind, title, body }` while the turn waits for an answer.
* `cdx.tasks.list()` -> every task the daemon still knows.
* `cdx.tasks.answer(id, question_id, answer)` -> `{ ok, error }`. `answer` uses the usual question
  fields (`choice`, `text`, `cancelled`); `always`, `daemon`, and `session` are downgraded to
  `once`, so a remote answer never creates a persistent grant.
* `cdx.tasks.cancel(id)` -> `{ ok, error }`; cancelling a finished task does nothing.

### 4.17. Interface Language (`i18n`)

The `i18n` plugin merges flat translation tables from all plugins and serves the catalog for the selected language. It loads first (`order: 0`) and keeps its own English base catalog.

* `cdx.bus.request("i18n:register", { id: cdx.id, tables: { en: {...}, ru: {...} } })` - replaces the plugin's tables for every language. Call it once from `setup(cdx)`.
* `cdx.bus.request("i18n:catalog", {})` -> `{ locale, revision, strings }` - the merged catalog for the selected language. Fetch it once per VM, cache it, and resolve a string with `strings[key] ?? key`.
* Tables are flat `key -> text` maps. Recommend `<plugin-id>.<Group>.<Name>` keys, for example `providers.Form.ApiKey`. The catalog always contains the merged `en` layer, so a key missing in the selected language falls back to English and then to the key itself.
* Layers are ordered by plugin `order`, and a later layer wins on the same key. A translation pack is an ordinary plugin that registers tables for other namespaces, so an external plugin can cover built-in strings without editing them.
* The web shell reads the catalog from `GET /api/plugins/i18n/catalog`; `GET /api/plugins/i18n/locales` lists the available languages and `POST /api/plugins/i18n/locale` selects one.
* A plugin that builds a client question in the control VM translates its title, body, details, and option labels from the same catalog. Keep an English literal as the fallback, so a disabled `i18n` never leaves bare keys in a prompt. It resolves panel titles and schema labels through the catalog, and page panels receive `api.t(key, vars)` and `api.locale`. Catalog values may contain `{name}` placeholders, which `t` fills from its second argument. Built-in pages, panels, and descriptors use keys from the base catalog; a plugin without keys keeps its literal text.
