package i18n

// messages maps a key to its translations. Keys are dotted and grouped by the
// page they appear on, so an untranslated string is easy to spot.
//
// A missing key falls back to the English text and, failing that, the key
// itself — a visibly wrong label is better than a blank page.
var messages = map[string]map[Lang]string{
	// ── Shared ──────────────────────────────────────────────────────────
	"app.title":          {DE: "Keyosk", EN: "Keyosk"},
	"nav.admin":          {DE: "Administration", EN: "Administration"},
	"nav.dashboard":      {DE: "Übersicht", EN: "Dashboard"},
	"nav.signout":        {DE: "Abmelden", EN: "Sign out"},
	"nav.privacy":        {DE: "Datenschutz", EN: "Privacy"},
	"nav.account":        {DE: "Konto", EN: "Account"},
	"privacy.title":      {DE: "Datenschutzhinweise", EN: "Privacy notice"},
	"privacy.changelang": {DE: "Sprache ändern", EN: "Change language"},
	"lang.label":         {DE: "Sprache", EN: "Language"},
	"nav.settings":       {DE: "Kontoeinstellungen", EN: "Account settings"},
	"nav.about":          {DE: "Über Keyosk", EN: "About Keyosk"},

	// ── About ───────────────────────────────────────────────────────────
	"about.title": {DE: "Über Keyosk", EN: "About Keyosk"},
	"about.intro": {
		DE: "Keyosk ist ein Selbstbedienungsportal für API-Schlüssel: Nach der Anmeldung erhält man einen persönlichen Schlüssel für die Sprachmodelle, die über LiteLLM bereitgestellt werden, und behält Ablauf und Verbrauch im Blick.",
		EN: "Keyosk is a self-service portal for API keys: after signing in, people get a personal key for the language models provided through LiteLLM and keep an eye on its expiry and usage.",
	},
	"about.docs":     {DE: "Dokumentation", EN: "Documentation"},
	"about.issues":   {DE: "Fehler melden", EN: "Report an issue"},
	"about.project":  {DE: "Projektseite", EN: "Project page"},
	"about.build":    {DE: "Build", EN: "Build"},
	"about.version":  {DE: "Version", EN: "Version"},
	"about.commit":   {DE: "Commit", EN: "Commit"},
	"about.modified": {DE: "mit lokalen Änderungen", EN: "with local changes"},
	"about.date":     {DE: "Commit-Datum", EN: "Commit date"},
	"about.go":       {DE: "Go-Version", EN: "Go version"},

	// ── Account settings ────────────────────────────────────────────────
	"account.title":      {DE: "Kontoeinstellungen", EN: "Account settings"},
	"account.username":   {DE: "Benutzername", EN: "Username"},
	"account.id":         {DE: "Benutzer-ID", EN: "User ID"},
	"account.subject":    {DE: "OIDC-Subject", EN: "OIDC subject"},
	"account.appearance": {DE: "Darstellung", EN: "Appearance"},
	"account.theme":      {DE: "Farbschema", EN: "Theme"},
	"account.browser":    {DE: "Wie im Browser", EN: "Browser setting"},
	"account.light":      {DE: "Hell", EN: "Light"},
	"account.dark":       {DE: "Dunkel", EN: "Dark"},
	"account.save":       {DE: "Speichern", EN: "Save"},
	"account.saved":      {DE: "Ihre Einstellungen wurden gespeichert.", EN: "Your settings have been saved."},

	// ── Dashboard ───────────────────────────────────────────────────────
	"dash.intro.title":     {DE: "Worum geht es?", EN: "What is this?"},
	"dash.intro.body":      {DE: "Über Keyosk erhalten Sie Ihren persönlichen API-Schlüssel für das KI-Gateway. Damit können Sie große Sprachmodelle (LLMs) direkt aus eigenen Skripten, Programmen und Werkzeugen nutzen, etwa aus einem Python-Skript, einer Chat-Anwendung wie Open WebUI oder einem Coding-Assistenten im Editor, statt nur über eine Chat-Webseite.", EN: "Keyosk issues your personal API key for the AI gateway. With it you can use large language models (LLMs) directly from your own scripts, programs and tools (for example a Python script, a chat app such as Open WebUI, or a coding assistant in your editor) rather than only through a chat website."},
	"dash.intro.usage":     {DE: "Das Gateway ist OpenAI-kompatibel, die meisten KI-Werkzeuge funktionieren also damit: Tragen Sie die Basis-URL und Ihren Schlüssel ein. Welche Modelle Sie nutzen können und in welchem Umfang, hängt von Ihrem Profil ab. Ihr Schlüssel ist persönlich; bitte geben Sie ihn nicht weiter.", EN: "The gateway speaks the OpenAI API, so most AI tools work with it: enter the base URL and your key. Which models you can use, and how much, depends on your profile. Your key is personal; please do not share it."},
	"dash.successor.title": {DE: "Dieses Portal wird eingestellt.", EN: "This portal is being retired."},
	"dash.successor.body":  {DE: "Bitte erzeugen Sie Ihren Schlüssel im neuen Portal:", EN: "Please create your key on the new portal:"},
	"dash.account":         {DE: "Ihr Konto", EN: "Your account"},

	// Shown instead of silently falling back when part of the page could not
	// be loaded.
	"dash.error.profile": {DE: "Ihr Profil konnte gerade nicht geladen werden. Ihre Limits, die verfügbaren Modelle und das Verlängerungsdatum werden deshalb nicht angezeigt. Bitte laden Sie die Seite später neu.", EN: "Your profile could not be loaded just now, so your limits, the models you can use and the extension date are not shown. Please reload the page later."},
	"dash.error.key":     {DE: "Ihr API-Schlüssel konnte gerade nicht geladen werden. Bitte laden Sie die Seite später neu.", EN: "Your API key could not be loaded just now. Please reload the page later."},
	"dash.key.missing":   {DE: "Das Gateway kennt Ihren API-Schlüssel nicht mehr, er funktioniert deshalb derzeit nicht. Taucht er nicht wieder auf, wird er bald entfernt. Sie können jederzeit einen neuen erstellen.", EN: "The gateway no longer recognises your API key, so it does not work for now. If it does not reappear, it will be removed soon. You can generate a new one at any time."},
	"dash.error.usage":   {DE: "Ein Teil Ihrer Verbrauchsdaten konnte gerade nicht abgerufen werden. Die Angaben unten sind daher möglicherweise unvollständig.", EN: "Some of your usage data could not be retrieved just now, so the figures below may be incomplete."},

	"dash.name":         {DE: "Name", EN: "Name"},
	"dash.email":        {DE: "E-Mail", EN: "Email"},
	"dash.profile":      {DE: "Profil", EN: "Profile"},
	"dash.profile.help": {DE: "Ihr Profil bestimmt, welche Modelle Sie nutzen können, wie lange Ihr Schlüssel gilt und wie viel Sie pro Zeitraum verbrauchen dürfen. Es wird von der Administration zugewiesen.", EN: "Your profile decides which models you can use, how long your key lasts and how much you may use per period. An administrator assigns it."},
	// Four sentences rather than one: what happens at the deadline depends on
	// what the administrator chose, and a notice promising the standard limits
	// would be wrong for a user whose key is about to be deleted instead.
	"dash.profile.until":         {DE: "Dieses Profil gilt bis zum %s. Danach gelten wieder die Standardgrenzen.", EN: "This profile applies until %s. The standard limits return afterwards."},
	"dash.profile.until.profile": {DE: "Dieses Profil gilt bis zum %s. Danach wechseln Sie auf das Profil „%s“.", EN: "This profile applies until %s. You then move to the %q profile."},
	"dash.profile.until.revoke":  {DE: "Dieses Profil gilt bis zum %s. Danach wird Ihr Schlüssel gelöscht; ein neuer lässt sich jederzeit erzeugen.", EN: "This profile applies until %s. Your key is deleted afterwards; you can generate a new one at any time."},
	"dash.profile.overdue":       {DE: "Dieses Profil galt bis zum %s. Die Umstellung erfolgt in Kürze automatisch.", EN: "This profile applied until %s. The change happens automatically, shortly."},
	"dash.usagelimit":            {DE: "Nutzungslimit", EN: "Usage limit"},
	"dash.usagelimit.note":       {DE: "Anfragen schlagen fehl, sobald das Limit erreicht ist, und funktionieren nach dem nächsten Zurücksetzen automatisch wieder (UTC: täglich um Mitternacht, wöchentlich am Montag, monatlich am Ersten).", EN: "Requests fail once the limit is reached and resume automatically at the next reset (UTC boundaries: daily at midnight UTC, weekly on Monday, monthly on the 1st)."},
	"dash.usagelimit.help":       {DE: "Ihr Kontingent zur fairen Nutzung. Anfragen schlagen fehl, sobald es aufgebraucht ist, und funktionieren nach dem nächsten Zurücksetzen automatisch wieder. Die Zurücksetzung erfolgt zu UTC-Zeiten. Mit „pro Schlüssel“ markierte Fenster zählen für jeden Schlüssel einzeln und beginnen mit einem neu erzeugten Schlüssel von vorn. Wird eine Anfrage abgelehnt, obwohl das Kontingent nicht aufgebraucht ist, lief wahrscheinlich noch eine andere Anfrage von Ihnen: Das Gateway hält deren höchstmögliche Kosten zurück, bis sie beantwortet ist. Mit max_tokens bleibt dieser Betrag klein.", EN: "Your fair-use allowance. Requests stop working once it is used up and start again automatically at the next reset. Resets happen on UTC boundaries. Windows marked \"per key\" count each key on its own and start over when you generate a new key. If a request is refused while the allowance is not used up, another request of yours was probably still running: the gateway sets its worst-case cost aside until it is answered. Sending max_tokens keeps that amount small."},
	"dash.quota.note":            {DE: "Anfragen schlagen fehl, sobald das Limit erreicht ist, und funktionieren beim nächsten Zurücksetzen automatisch wieder (UTC: täglich um Mitternacht UTC, wöchentlich montags, monatlich am 1.).", EN: "Requests fail once the limit is reached and resume automatically at the next reset (UTC boundaries: daily at midnight UTC, weekly on Monday, monthly on the 1st)."},

	"dash.apikey":       {DE: "API-Schlüssel", EN: "API key"},
	"dash.key":          {DE: "Schlüssel", EN: "Key"},
	"dash.expires":      {DE: "Gültig bis", EN: "Expires"},
	"dash.expires.help": {DE: "Wann dieser Schlüssel ungültig wird, in der Zeitzone Ihres Geräts. Mit „Verlängern“ erhalten Sie jederzeit einen vollen neuen Zeitraum, beliebig oft.", EN: "When this key stops working, in your device's time zone. Click Extend for a full new period — you can do that at any time, as often as you like."},
	"dash.privacy":      {DE: "Datenschutzhinweise zur API-Nutzung", EN: "Privacy notice for API use"},
	"dash.nokey":        {DE: "Sie haben noch keinen API-Schlüssel.", EN: "You don't have an API key yet."},
	"dash.generate":     {DE: "API-Schlüssel erzeugen", EN: "Generate API key"},
	"dash.extend":       {DE: "Verlängern", EN: "Extend"},
	"dash.extend.until": {DE: "gültig bis", EN: "until"},
	"dash.regenerate":   {DE: "Neu erzeugen", EN: "Regenerate"},
	"dash.delete":       {DE: "Löschen", EN: "Delete"},
	"dash.days":         {DE: "Tage", EN: "days"},
	"dash.copy":         {DE: "Kopieren", EN: "Copy"},
	"dash.copied":       {DE: "Kopiert!", EN: "Copied!"},

	"dash.newkey.warning": {DE: "Speichern Sie Ihren API-Schlüssel jetzt.", EN: "Save your API key now."},
	"dash.newkey.note":    {DE: "Er wird nach dem Verlassen dieser Seite nicht erneut angezeigt.", EN: "It will not be shown again after you leave this page."},

	"dash.usage":                  {DE: "Schlüssel verwenden", EN: "Using your key"},
	"dash.usage.note":             {DE: "Konfigurieren Sie Ihren KI-Client mit diesen Einstellungen:", EN: "Configure your AI client with these settings:"},
	"dash.usage.nokey":            {DE: "Sobald Sie oben einen Schlüssel erzeugt haben, konfigurieren Sie Ihren KI-Client mit diesen Einstellungen:", EN: "Once you have generated a key above, configure your AI client with these settings:"},
	"dash.baseurl":                {DE: "Basis-URL", EN: "Base URL"},
	"dash.models":                 {DE: "Verfügbare Modelle", EN: "Available models"},
	"dash.usagestats":             {DE: "Ihr Verbrauch", EN: "Your usage"},
	"dash.usagestats.note":        {DE: "Ihr Kontingent wird in Kosten gemessen; die Verlaufsgrafik zeigt die Tokens, die Sie in den letzten %d Tagen mit all Ihren Schlüsseln verbraucht haben, und läuft mit einem neu erzeugten Schlüssel weiter. Das längste Kontingent gilt für Sie, nicht für den einzelnen Schlüssel: Ein neu erzeugter Schlüssel setzt es nicht zurück.", EN: "Your allowance is measured in cost; the history chart shows the tokens you used over the last %d days with all your keys, and carries on when you generate a new key. The longest allowance applies to you rather than to a single key, so generating a new key does not reset it."},
	"dash.usagestats.perkey":      {DE: "Kürzere Kontingente gelten pro Schlüssel und schützen vor unbeabsichtigt hohem Verbrauch; mit einem neuen Schlüssel beginnen sie von vorn.", EN: "Shorter ones apply per key, as a guard against runaway spend, and start over with a new key."},
	"dash.usagestats.total":       {DE: "insgesamt", EN: "in total"},
	"dash.usagestats.chart.day":   {DE: "Tokens pro Tag, letzte %d Tage", EN: "Tokens per day, last %d days"},
	"dash.usagestats.chart.week":  {DE: "Tokens pro Woche, letzte %d Tage", EN: "Tokens per week, last %d days"},
	"dash.usagestats.chart.month": {DE: "Tokens pro Monat, letzte %d Tage", EN: "Tokens per month, last %d days"},
	"dash.usagestats.chart.help":  {DE: "Die Tokens, die Ihre Anfragen mit all Ihren Schlüsseln verbraucht haben, gezählt nach Tagen in UTC. Ihr Kontingent wird in Kosten gemessen, nicht in Tokens; zeigen Sie auf einen Balken oder tippen Sie ihn an, um beides zu sehen.", EN: "Tokens your requests used across all your keys, counted by UTC day. Your allowance is measured in cost, not tokens; hover over or tap a bar to see both."},
	"admin.form.quota.add":        {DE: "Fenster hinzufügen", EN: "Add window"},
	"admin.form.quota.amount":     {DE: "Betrag", EN: "Amount"},
	"admin.form.quota.unit":       {DE: "Einheit:", EN: "Unit:"},

	// What the profile form says about a quota window before it posts.
	"admin.form.quota.duplicate": {DE: "Dieser Zeitraum ist schon in einem anderen Fenster gesetzt.", EN: "This period is already set in another window."},
	"admin.form.quota.exceeds":   {DE: "Erlaubt mehr als das Fenster „{period}“ und würde daher nie greifen.", EN: "Allows more than the {period} window, so it would never take effect."},

	"period.hour":             {DE: "pro Stunde", EN: "per hour"},
	"period.day":              {DE: "pro Tag", EN: "per day"},
	"period.week":             {DE: "pro Woche", EN: "per week"},
	"period.month":            {DE: "pro Monat", EN: "per month"},
	"dash.quota.of":           {DE: "von", EN: "of"},
	"dash.quota.costnote":     {DE: "Das Kontingent wird in Kosten gemessen, nicht in Tokens: Teurere Modelle verbrauchen es schneller.", EN: "Your allowance is measured in cost, not tokens: pricier models use it up faster."},
	"dash.quota.used":         {DE: "verbraucht", EN: "used"},
	"dash.quota.perkey":       {DE: "pro Schlüssel", EN: "per key"},
	"dash.quota.resets":       {DE: "Zurücksetzung", EN: "Resets"},
	"dash.quota.unlimited":    {DE: "Für dieses Profil gilt kein Verbrauchslimit.", EN: "This profile has no usage limit."},
	"dash.usagestats.none":    {DE: "Bisher wurde noch kein Verbrauch verzeichnet.", EN: "No usage recorded yet."},
	"dash.tokens":             {DE: "Tokens", EN: "tokens"},
	"dash.usagestats.bymodel": {DE: "Nach Modell", EN: "By model"},
	"dash.col.model":          {DE: "Modell", EN: "Model"},
	"dash.col.model.unknown":  {DE: "unbekannt", EN: "unknown"},
	"dash.col.requests":       {DE: "Anfragen", EN: "Requests"},
	"dash.col.input":          {DE: "Eingabe-Tokens", EN: "Input tokens"},
	"dash.col.output":         {DE: "Ausgabe-Tokens", EN: "Output tokens"},
	"dash.col.total":          {DE: "Gesamt", EN: "Total"},
	"dash.models.help":        {DE: "Die Modelle, die Ihr Schlüssel verwenden darf. Klicken Sie auf ein Modell, um den Namen zu kopieren — das Beispiel darunter wechselt zu diesem Modell.", EN: "The models your key may use. Click one to copy its name; the example below switches to it."},
	"dash.models.curltitle":   {DE: "Beispielanfrage für", EN: "Example request for"},
	"dash.models.retiring":    {DE: "wird entfernt", EN: "retiring"},
	"dash.models.curlnote":    {DE: "Der Schlüssel wird aus der Umgebungsvariablen LLM_API_KEY gelesen — setzen Sie sie zuerst, damit er weder im Code noch in der Shell-History landet.", EN: "The key is read from the LLM_API_KEY environment variable — set it first so it stays out of your code and shell history."},
	"dash.baseurl.help":       {DE: "Richten Sie Ihren KI-Client auf diese Adresse und hinterlegen Sie Ihren API-Schlüssel. Die Schnittstelle ist OpenAI-kompatibel, funktioniert also mit den üblichen Werkzeugen.", EN: "Point your AI client at this address and give it your API key. It speaks the OpenAI API, so any OpenAI-compatible tool works."},

	"dash.confirm.regenerate": {DE: "Damit wird Ihr aktueller Schlüssel ungültig und ein neuer erzeugt. Fortfahren?", EN: "This will revoke your current key and generate a new one. Continue?"},
	"dash.confirm.delete":     {DE: "API-Schlüssel löschen? Sie verlieren sofort den Zugriff.", EN: "Delete your API key? You will lose access immediately."},

	"dash.expiry.expired":      {DE: "Ihr Schlüssel ist abgelaufen.", EN: "Your key has expired."},
	"dash.expiry.expired.note": {DE: "Erzeugen Sie einen neuen, um den Zugriff wiederherzustellen.", EN: "Generate a new one to restore access."},
	"dash.expiry.day":          {DE: "Ihr Schlüssel läuft in weniger als einem Tag ab.", EN: "Your key expires in less than a day."},
	"dash.expiry.day.note":     {DE: "Verlängern Sie ihn, um den Zugriff zu behalten.", EN: "Extend it to keep your access."},
	"dash.expiry.soon.note":    {DE: "Verlängern Sie ihn jetzt, um Unterbrechungen zu vermeiden.", EN: "Extend it now to avoid interruption."},

	"dash.time.in":      {DE: "in", EN: "in"},
	"dash.time.now":     {DE: "jeden Moment", EN: "any moment now"},
	"dash.time.minute":  {DE: "Minute", EN: "minute"},
	"dash.time.minutes": {DE: "Minuten", EN: "minutes"},
	"dash.time.hour":    {DE: "Stunde", EN: "hour"},
	"dash.time.hours":   {DE: "Stunden", EN: "hours"},
	"dash.time.day":     {DE: "Tag", EN: "day"},
	"dash.time.days":    {DE: "Tagen", EN: "days"},
	"badge.daysleft":    {DE: "T übrig", EN: "d left"},
	"badge.expired":     {DE: "abgelaufen", EN: "expired"},
	"badge.left":        {DE: "T übrig", EN: "d left"},

	// ── Admin ───────────────────────────────────────────────────────────
	"admin.title":    {DE: "Keyosk — Administration", EN: "Keyosk — Admin"},
	"admin.profiles": {DE: "Profile", EN: "Profiles"},
	"admin.users":    {DE: "Benutzende", EN: "Users"},
	"admin.audit":    {DE: "Audit-Log", EN: "Audit log"},

	// The limit sync card: whether keys carry their profiles' current limits.
	"admin.sync.title":       {DE: "Aktualisierung der API-Schlüssel", EN: "API Key Updates"},
	"admin.sync.queue":       {DE: "Warteschlange", EN: "Update queue"},
	"admin.sync.ok":          {DE: "Alle Schlüssel haben die aktuellen Limits ihres Profils.", EN: "All keys carry their profile's current limits."},
	"admin.sync.pending":     {DE: "%d Schlüssel warten noch auf die aktuellen Limits ihres Profils.", EN: "%d keys are still waiting for their profile's current limits."},
	"admin.sync.pending.one": {DE: "%d Schlüssel wartet noch auf die aktuellen Limits seines Profils.", EN: "%d key is still waiting for its profile's current limits."},
	"admin.sync.running":     {DE: "Die Übertragung läuft gerade.", EN: "The update is running now."},
	"admin.sync.next":        {DE: "Der nächste Durchlauf beginnt spätestens in %s.", EN: "The next run starts within %s."},
	"admin.sync.failed":      {DE: "Bei %d davon ist der letzte Versuch fehlgeschlagen; sie werden automatisch erneut versucht.", EN: "%d of them failed on the last attempt and are retried automatically."},
	"admin.sync.failed.one":  {DE: "Bei %d davon ist der letzte Versuch fehlgeschlagen; er wird automatisch erneut versucht.", EN: "%d of them failed on the last attempt and is retried automatically."},
	"admin.sync.last":        {DE: "Letzter Durchlauf beendet: %s", EN: "Last run finished: %s"},
	"admin.sync.unavailable": {DE: "Der Stand der Übertragung konnte nicht geladen werden.", EN: "The update status could not be loaded."},
	"admin.sync.failures":    {DE: "Fehlgeschlagene Schlüssel", EN: "Failed keys"},
	"admin.sync.col.key":     {DE: "Schlüssel", EN: "Key"},
	"admin.sync.col.error":   {DE: "Fehler", EN: "Error"},
	"admin.sync.col.when":    {DE: "Zeitpunkt", EN: "When"},
	"admin.sync.more":        {DE: "… und %d weitere", EN: "… and %d more"},
	"admin.sync.badge":       {DE: "ausstehend", EN: "pending"},
	"admin.sync.badge.help":  {DE: "So viele Schlüssel mit diesem Profil haben die aktuellen Limits noch nicht erhalten.", EN: "This many keys on this profile have not received the current limits yet."},

	"admin.col.name":          {DE: "Name", EN: "Name"},
	"admin.col.description":   {DE: "Beschreibung", EN: "Description"},
	"admin.col.models":        {DE: "Modelle", EN: "Models"},
	"admin.col.expiry":        {DE: "Gültigkeit", EN: "Expiry"},
	"admin.col.quota":         {DE: "Kontingent", EN: "Quota"},
	"admin.col.email":         {DE: "E-Mail", EN: "Email"},
	"admin.col.oidcsub":       {DE: "OIDC-Subject", EN: "OIDC subject"},
	"admin.col.profile":       {DE: "Profil", EN: "Profile"},
	"admin.col.apikey":        {DE: "API-Schlüssel", EN: "API key"},
	"admin.col.changeprofile": {DE: "Profil ändern", EN: "Change profile"},
	"admin.col.when":          {DE: "Zeitpunkt", EN: "When"},
	"admin.col.action":        {DE: "Aktion", EN: "Action"},
	"admin.col.actor":         {DE: "Ausgeführt von", EN: "Actor"},
	"admin.col.subject":       {DE: "Betroffen", EN: "Subject"},
	"admin.col.detail":        {DE: "Detail", EN: "Detail"},

	"admin.until":      {DE: "Befristet bis", EN: "Until"},
	"admin.until.help": {DE: "Leer lassen für eine dauerhafte Zuweisung.", EN: "Leave empty for a permanent assignment."},
	"admin.thenswitch": {DE: "Danach wechseln zu", EN: "Then switch to"},
	"admin.thenrevoke": {DE: "Stattdessen Schlüssel löschen", EN: "Delete the key instead"},
	// The users table sums up a deadline under the profile name.
	"admin.user.until":       {DE: "bis %s", EN: "until %s"},
	"admin.user.then":        {DE: "danach %s", EN: "then %s"},
	"admin.user.thenrevoke":  {DE: "danach wird der Schlüssel gelöscht", EN: "then the key is deleted"},
	"admin.user.thendefault": {DE: "danach gilt wieder das Standardprofil", EN: "then back to the default"},

	"admin.all":     {DE: "alle", EN: "all"},
	"admin.none":    {DE: "keiner", EN: "none"},
	"admin.default": {DE: "Standard", EN: "default"},
	// "No profile of their own": the user follows whichever profile is the
	// default, which is not the same as picking that profile by name.
	"admin.default.follow":  {DE: "Standardprofil folgen", EN: "Follow the default"},
	"admin.default.current": {DE: "(derzeit: %s)", EN: "(currently: %s)"},
	"admin.default.follows": {DE: "folgt dem Standardprofil", EN: "follows the default"},
	// The notice at the top of the panel while the default has no quota.
	"admin.default.unlimited.title": {DE: "Das Standardprofil ist unbegrenzt", EN: "The default profile is unlimited"},
	"admin.default.unlimited.body":  {DE: "Das Standardprofil „%s“ hat kein Nutzungslimit, daher können alle Nutzenden ohne eigenes Profil unbegrenzt Kosten verursachen. Geben Sie ihm ein Limit oder machen Sie ein begrenztes Profil zum Standard.", EN: "The default profile %q has no usage limit, so every user without a profile of their own can spend without a cap. Give it a limit or make a limited profile the default."},
	"admin.edit":                    {DE: "Bearbeiten", EN: "Edit"},
	"admin.delete":                  {DE: "Löschen", EN: "Delete"},
	"admin.revoke.key":              {DE: "Schlüssel widerrufen", EN: "Revoke key"},
	"admin.actions":                 {DE: "Aktionen", EN: "Actions"},
	// Why a menu entry is greyed out, shown under it.
	"admin.delete.default":            {DE: "Das Standardprofil kann nicht gelöscht werden.", EN: "The default profile cannot be deleted."},
	"admin.revoke.nokey":              {DE: "Kein Schlüssel vorhanden.", EN: "There is no key."},
	"admin.key.missing":               {DE: "fehlt seit", EN: "missing since"},
	"admin.key.missing.help":          {DE: "Das Gateway kennt diesen Schlüssel nicht mehr. Der Eintrag wird entfernt, wenn er nach Ablauf der Karenzzeit nicht wieder auftaucht.", EN: "The gateway no longer has this key. The record is removed if it has not reappeared once the grace period has passed."},
	"admin.save":                      {DE: "Speichern", EN: "Save"},
	"admin.cancel":                    {DE: "Abbrechen", EN: "Cancel"},
	"admin.noprofiles":                {DE: "Noch keine Profile.", EN: "No profiles yet."},
	"admin.nousers":                   {DE: "Noch keine Benutzenden.", EN: "No users yet."},
	"admin.noevents":                  {DE: "Noch keine Ereignisse erfasst.", EN: "No events recorded yet."},
	"admin.audit.note":                {DE: "Die 500 jüngsten Schlüssel- und Profiländerungen. Der Filter durchsucht nur diese.", EN: "The 500 most recent key and profile changes. The filter searches only these."},
	"admin.models":                    {DE: "Modelle", EN: "Models"},
	"admin.models.note":               {DE: "Ein als auslaufend markiertes Modell wird den Nutzenden eine Stunde später angekündigt. Alle anderen Änderungen an den Modellen erkennt Keyosk selbst.", EN: "A model marked as retiring is announced to its users an hour later. Keyosk detects every other change to the models itself."},
	"admin.models.col.model":          {DE: "Modell", EN: "Model"},
	"admin.models.col.profiles":       {DE: "Profile", EN: "Profiles"},
	"admin.models.col.status":         {DE: "Status", EN: "Status"},
	"admin.models.retiring":           {DE: "Läuft aus", EN: "Retiring"},
	"admin.models.retiring.by":        {DE: "markiert von", EN: "marked by"},
	"admin.models.retiring.announced": {DE: "angekündigt", EN: "announced"},
	"admin.models.retiring.waiting":   {DE: "noch nicht angekündigt", EN: "not announced yet"},
	"admin.models.gone":               {DE: "nicht im Gateway", EN: "not on the gateway"},
	"admin.models.pending.removed":    {DE: "entfällt seit %s, Ankündigung %s", EN: "gone since %s, to be announced %s"},
	"admin.models.pending.added":      {DE: "neu seit %s, Ankündigung %s", EN: "new since %s, to be announced %s"},
	"admin.models.mark":               {DE: "Als auslaufend markieren", EN: "Mark as retiring"},
	"admin.models.unmark":             {DE: "Markierung entfernen", EN: "Remove mark"},
	"admin.models.empty":              {DE: "Keine Modelle bekannt.", EN: "No models known."},
	"admin.models.wording":            {DE: "Wortlaut der Hinweise", EN: "Wording of the notices"},
	"admin.models.wording.note":       {DE: "Die Listen der Modelle fügt Keyosk selbst hinzu.", EN: "The lists of models are added by Keyosk."},
	"admin.models.subject.de":         {DE: "Betreff (Deutsch)", EN: "Subject (German)"},
	"admin.models.subject.en":         {DE: "Betreff (Englisch)", EN: "Subject (English)"},
	"admin.models.text.de":            {DE: "Text (Deutsch)", EN: "Text (German)"},
	"admin.models.text.en":            {DE: "Text (Englisch)", EN: "Text (English)"},
	"admin.filter":                    {DE: "Filtern …", EN: "Filter…"},
	"admin.filter.nomatch":            {DE: "Keine Einträge passen zum Filter.", EN: "No entries match the filter."},

	"admin.admins":              {DE: "Administration", EN: "Admins"},
	"admin.admins.note":         {DE: "Wer auf diese Seite zugreifen darf. Niemand kann sich die eigenen Rechte entziehen.", EN: "Who may reach this page. Nobody can remove their own rights."},
	"admin.admins.self":         {DE: "Sie", EN: "you"},
	"admin.admins.revoke":       {DE: "Entfernen", EN: "Remove"},
	"admin.admins.revoke.self":  {DE: "Die eigenen Rechte kann niemand entziehen.", EN: "Nobody can remove their own rights."},
	"admin.admins.none":         {DE: "Kein Konto hat Administratorrechte.", EN: "No account holds admin rights."},
	"admin.admins.group":        {DE: "Administratoren sind die Mitglieder der Gruppe %s im Login-System. Die Mitgliedschaft wird bei jeder Anmeldung gelesen; diese Liste zeigt, wer bei der letzten Anmeldung Mitglied war.", EN: "Admins are the members of the group %s in the login system. Membership is read at each login, so this list shows who was a member when they last logged in."},
	"admin.admins.group.none":   {DE: "Aus dieser Gruppe hat sich noch niemand angemeldet.", EN: "Nobody from this group has logged in yet."},
	"admin.admins.promote":      {DE: "Jemanden zum Administrator machen", EN: "Make someone an admin"},
	"admin.admins.promote.note": {DE: "Nur Personen, die sich schon einmal bei Keyosk angemeldet haben, können ausgewählt werden. Das Recht wird am Konto hinterlegt, nicht an der E-Mail-Adresse.", EN: "Only people who have logged in to Keyosk before can be chosen. The right is recorded on the account, not on the email address."},
	"admin.admins.filter":       {DE: "Nach Name oder E-Mail filtern", EN: "Filter by name or email"},
	"admin.admins.choose":       {DE: "Konto auswählen", EN: "Choose an account"},
	"admin.admins.grant":        {DE: "Zum Administrator machen", EN: "Make admin"},

	"admin.form.new":           {DE: "Neues Profil", EN: "New profile"},
	"admin.form.edit":          {DE: "Profil bearbeiten:", EN: "Edit profile:"},
	"admin.form.create":        {DE: "Profil anlegen", EN: "Create profile"},
	"admin.form.update":        {DE: "Profil aktualisieren", EN: "Update profile"},
	"admin.form.models":        {DE: "Erlaubte Modelle", EN: "Allowed models"},
	"admin.form.models.hint":   {DE: "Leer lassen, um alle Modelle zu erlauben.", EN: "Leave blank to allow all models."},
	"admin.form.tpm":           {DE: "TPM-Limit", EN: "TPM limit"},
	"admin.form.rpm":           {DE: "RPM-Limit", EN: "RPM limit"},
	"admin.form.validity":      {DE: "Gültigkeit (Tage)", EN: "Key validity (days)"},
	"admin.form.validity.hint": {DE: "Wie lange ein erzeugter Schlüssel gilt. Leer = Server-Standard.", EN: "How long a generated key lasts. Blank uses the server default."},
	"admin.form.quota":         {DE: "Nutzungslimit (Kosten)", EN: "Usage limit (cost)"},
	"admin.form.quota.hint":    {DE: "Ausgabenkontingent pro Zeitraum, z. B. 0.10. Leer bedeutet kein Limit. Das längste Fenster gilt für die Person über alle Schlüssel; kürzere gelten pro Schlüssel und beginnen mit einem neu erzeugten Schlüssel von vorn.", EN: "Spend allowance per period, e.g. 0.10. Blank means no limit. The longest window applies to the person across all keys; shorter ones apply per key and start over when a key is regenerated."},
	"admin.form.period":        {DE: "Limit zurücksetzen", EN: "Limit resets"},
	"admin.form.period.hint":   {DE: "Anfragen schlagen fehl, sobald das Limit erreicht ist, und funktionieren beim nächsten Zurücksetzen wieder. Zeitpunkte in UTC (täglich = Mitternacht UTC).", EN: "Requests fail once the limit is hit, then resume automatically at the next reset. Boundaries are UTC (daily = midnight UTC)."},
	"admin.form.default":       {DE: "Standardprofil", EN: "Default profile"},
	"admin.form.default.hint":  {DE: "Um den Standard zu ändern, ein anderes Profil als Standard markieren.", EN: "To change the default, mark another profile as default."},
	"admin.form.unlimited":     {DE: "unbegrenzt", EN: "unlimited"},
	"admin.form.serverdefault": {DE: "Server-Standard", EN: "server default"},

	"period.none":    {DE: "kein Limit", EN: "no limit"},
	"period.hourly":  {DE: "stündlich", EN: "hourly"},
	"period.daily":   {DE: "täglich", EN: "daily"},
	"period.weekly":  {DE: "wöchentlich", EN: "weekly"},
	"period.monthly": {DE: "monatlich", EN: "monthly"},

	"period.perhour":  {DE: "pro Stunde", EN: "per hour"},
	"period.perday":   {DE: "pro Tag", EN: "per day"},
	"period.perweek":  {DE: "pro Woche", EN: "per week"},
	"period.permonth": {DE: "pro Monat", EN: "per month"},

	// ── Tooltips ────────────────────────────────────────────────────────
	"help.tpm":            {DE: "Token pro Minute. Begrenzt, wie schnell ein Schlüssel Token verbrauchen darf, und glättet Lastspitzen. Das Gesamtvolumen begrenzt das Nutzungslimit.", EN: "Tokens per minute. Caps how fast a key can consume tokens, smoothing out bursts. It does not limit the total — use the usage limit for that."},
	"help.rpm":            {DE: "Anfragen pro Minute. Begrenzt die Anzahl der API-Aufrufe pro Minute, unabhängig von deren Größe.", EN: "Requests per minute. Caps how many API calls a key can make each minute, regardless of their size."},
	"help.expiry":         {DE: "Wie lange ein neu erzeugter Schlüssel gültig bleibt. Nutzende können ihn selbst um einen vollen Zeitraum verlängern.", EN: "How long a newly generated key stays valid. Users can extend it themselves for another full period."},
	"help.quota":          {DE: "Ausgabenkontingent und wie oft es zurückgesetzt wird. Anfragen schlagen fehl, sobald es aufgebraucht ist, und funktionieren nach dem Zurücksetzen wieder.", EN: "Fair-use spend allowance and how often it resets. Requests fail once it is used up, then resume at the next reset."},
	"help.models":         {DE: "Beschränkt dieses Profil auf bestimmte Modelle. Leer lassen, um alle Modelle des Gateways zu erlauben.", EN: "Restrict this profile to specific models. Leave blank to allow every model the gateway offers."},
	"help.validity":       {DE: "Wie viele Tage ein erzeugter Schlüssel gilt. Studierende z. B. 30, Beschäftigte 365. Nutzende können jederzeit um einen vollen Zeitraum verlängern. Leer = Server-Standard.", EN: "How many days a generated key lasts. Students might get 30, staff 365. Users can click Extend for another full period at any time. Blank uses the server default."},
	"help.usagelimit":     {DE: "Wie viel pro Zeitraum ausgegeben werden darf, in der Einheit, in der das Gateway Modelle bepreist. Ist das Kontingent verbraucht, schlagen Anfragen fehl, bis der Zeitraum zurückgesetzt wird. Mehrere Fenster gelten gleichzeitig — etwa 0,10 pro Tag und 2 pro Monat —, das jeweils engste greift. Nur das längste Fenster gilt für die Person, über alle ihre Schlüssel hinweg und auch nach einem neu erzeugten Schlüssel. Kürzere Fenster gelten für jeden Schlüssel einzeln und beginnen mit einem neuen Schlüssel von vorn: Sie schützen Nutzende vor unbeabsichtigt hohem Verbrauch, begrenzen aber nicht die Ausgaben der Person. Ohne Fenster gilt kein Limit. Die Zurücksetzung erfolgt zu festen UTC-Zeitpunkten: täglich um Mitternacht UTC, wöchentlich montags, monatlich am 1. Jedes Fenster sollte einige Anfragen des größten angebotenen Modells im ungünstigsten Fall fassen: Das Gateway hält die höchstmöglichen Kosten einer Anfrage zurück, bis sie beantwortet ist, und ein zu kleines Fenster lehnt parallele Anfragen ab, bevor das Kontingent aufgebraucht ist.", EN: "How much may be spent per period, in the unit the gateway prices models in. Once spent, requests fail until the period resets. Several windows apply at once — say 0.10 per day and 2 per month — and the tightest one binds. Only the longest window applies to the person, across all their keys and through a key rotation. Shorter windows apply to each key on its own and start over with a new key: they protect users against runaway spend rather than cap what the person spends. No windows means no limit. Resets happen on fixed UTC boundaries: daily at midnight UTC, weekly on Monday, monthly on the 1st. Make each window large enough for a few worst-case requests of the largest model on offer: the gateway sets a request's worst-case cost aside until it is answered, and a window too small for that refuses parallel requests before the allowance is spent."},
	"help.defaultprofile": {DE: "Gilt für alle Nutzenden ohne ausdrücklich zugewiesenes Profil. Genau ein Profil ist Standard; ein neues zu markieren verschiebt ihn.", EN: "Applied to every user who has not been assigned a profile explicitly. Exactly one profile is the default; marking a new one moves it."},

	// ── Flash messages ──────────────────────────────────────────────────
	"flash.profile.created": {DE: "Profil angelegt", EN: "Profile created"},
	"flash.profile.updated": {DE: "Profil aktualisiert", EN: "Profile updated"},
	"flash.profile.deleted": {DE: "Profil gelöscht", EN: "Profile deleted"},
	"flash.user.updated":    {DE: "Profil der Person aktualisiert", EN: "User profile updated"},
	"flash.key.revoked":     {DE: "Schlüssel widerrufen", EN: "Key revoked"},
	"flash.name.required":   {DE: "Name ist erforderlich", EN: "Name is required"},
	"flash.period.invalid":  {DE: "Ungültiger Zeitraum", EN: "Invalid quota period"},
	"flash.nokey":           {DE: "Diese Person hat keinen Schlüssel", EN: "User has no key"},
	"flash.failed":          {DE: "Aktion fehlgeschlagen", EN: "Action failed"},

	// ── Model change notices ────────────────────────────────────────────
	"notice.retiring": {DE: "Bald nicht mehr verfügbar", EN: "Going away soon"},
	"notice.removed":  {DE: "Nicht mehr verfügbar", EN: "No longer available"},
	"notice.added":    {DE: "Neu", EN: "New"},
	"notice.title":    {DE: "Änderungen an Ihren Modellen", EN: "Changes to your models"},
	"notice.ok":       {DE: "OK", EN: "OK"},
	"notice.note":     {DE: "Ihre Modelle haben sich geändert", EN: "Your models have changed"},
	"notice.details":  {DE: "Details", EN: "Details"},
	"notice.dismiss":  {DE: "Hinweis ausblenden", EN: "Hide this note"},
}

// T returns the message for key in lang, falling back to English and then to
// the key itself so a missing translation is visible rather than blank.
func T(lang Lang, key string) string {
	m, ok := messages[key]
	if !ok {
		return key
	}
	if s, ok := m[lang]; ok && s != "" {
		return s
	}
	if s, ok := m[EN]; ok && s != "" {
		return s
	}
	return key
}
