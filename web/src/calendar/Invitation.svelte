<script>
  import "../../static/css/calendar.css";
  import "../../static/css/calendar_picker.css";
  import "../../static/css/mail_invitation.css";
  import { api, compose, navigate, toast } from "../api.js";
  import Icon from "../Icon.svelte";
  import Location from "./Location.svelte";
  import Guests from "./Guests.svelte";
  import Status from "./Status.svelte";
  import Reminders from "./Reminders.svelte";
  import ReplyForm from "./ReplyForm.svelte";
  import ReplyDelivery from "./ReplyDelivery.svelte";
  import { formValues, modal, viewportHeaders } from "./calendar.js";

  let { id = null, url = "", invitation = null, onupdate = () => {}, onclose } = $props();
  const heading = $props.id();
  let view = $state(null);
  let preview = $state(null);
  let pending = $state(false);
  let error = $state("");
  let sheet = $state("");
  let conflict = $state(null);
  let request;
  let standalone = $derived(!!url && !id && !invitation);
  let source = $derived(view?.ReplyOptions?.Calendars?.length > 1 ? "" : view?.Calendar);

  async function loadPreview(messageID, signal) {
    try {
      const result = await api(`/messages/${messageID}/invite`, { signal, headers: viewportHeaders() });
      if (!signal.aborted) preview = result;
    } catch (problem) {
      if (!signal.aborted && problem.status !== 404) error = problem.message;
    }
  }

  $effect(() => {
    const messageID = id;
    if (!messageID) return;
    const controller = new AbortController();
    preview = null;
    view = null;
    error = "";
    void loadPreview(messageID, controller.signal);
    return () => { controller.abort(); request?.abort(); };
  });

  $effect(() => {
    if (invitation) view = invitation;
    else if (url) {
      void open(url, false);
      return () => request?.abort();
    }
  });

  async function open(path, inline = true) {
    request?.abort();
    const controller = new AbortController();
    request = controller;
    pending = true;
    error = "";
    try {
      const result = await api(path, { signal: controller.signal, headers: viewportHeaders() });
      if (!controller.signal.aborted) {
        view = result?.Invitation ?? result?.Calendar?.Invitation;
        if (!view && inline) error = "Couldn’t open this invitation.";
        sheet = "";
      }
    } catch (problem) {
      if (!controller.signal.aborted) error = problem.message;
    } finally {
      if (!controller.signal.aborted) pending = false;
    }
  }

  function show(event, path) {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button) return;
    event.preventDefault();
    void open(path);
  }

  function close() {
    if (sheet) {
      sheet = "";
      conflict = null;
    } else if (onclose) onclose();
    else if (standalone) navigate(view?.BackURL || "/");
    else {
      view = null;
      error = "";
    }
  }

  function cancel(event) {
    event.preventDefault();
    close();
  }

  async function submit(action, values) {
    if (pending) return;
    pending = true;
    error = "";
    const data = values instanceof FormData ? new URLSearchParams(values) : new URLSearchParams(values);
    data.set("csrf_token", view.CSRF);
    try {
      const result = await api(action, { method: "POST", body: data, headers: viewportHeaders() });
      if (result?.Invitation) view = result.Invitation;
      if (view.Notice) toast(view.Notice);
      const invalid = view.Error || view.CopyError || view.ForwardError;
      if (!invalid) {
        if (sheet === "forward") toast("Invitation forward queued.");
        sheet = "";
        refreshPreview();
        await onupdate(view);
        if (standalone && view.ActivityURL !== url) navigate(view.ActivityURL, true);
      }
    } catch (problem) {
      if (problem.data?.Invitation) view = problem.data.Invitation;
      else error = problem.data?.Error || problem.message;
    } finally {
      pending = false;
    }
  }

  function refreshPreview() {
    if (id) void loadPreview(id, new AbortController().signal);
  }

  function ignore() {
    return submit(view.IgnoreAction, { ignored: view.Ignored ? "0" : "1" });
  }
</script>

{#if id && preview?.HasCard}
  <div class="mail-invite-preview" data-mail-invite-preview>
    <a href={preview.ActivityURL} class="mail-invite-preview-link" aria-haspopup="dialog" onclick={(event) => show(event, preview.ActivityURL)}>
      <span class="mail-invite-preview-icon"><Icon name="calendar-days" class="size-4" /></span>
      <span class="mail-invite-preview-info">
        <span class="mail-invite-preview-title">
          <span class="truncate">{preview.Title}</span>
          <span class={["mail-invite-preview-status", preview.Cancelled && "is-cancelled"]} data-rsvp-response={preview.Preview?.Response || undefined}>{preview.Preview?.Label}</span>
        </span>
        {#if preview.When}<span class="mail-invite-preview-time">{preview.When}</span>{/if}
      </span>
      <span class="mail-invite-preview-cta"><span class="sr-only">View invitation</span><Icon name="chevron-right" class="size-4 shrink-0" /></span>
    </a>
    {#if error && !view}<p class="mail-invite-preview-error" role="alert">{error}</p>{/if}
  </div>
{/if}

{#snippet activity()}
  <div class="mail-invite-content">
    <header class="mail-invite-header">
      <div class="mail-invite-heading">
        <h1 id={heading}>Invitation{view.IncomingReply?.Label ? " response" : ""}</h1>
        {#if view.Ignored}<Status status="ignored" label="Ignored" />
        {:else if view.ShowButtons && !view.MyStatus}<Status status="needs-action" label="Needs response" />{/if}
      </div>
      {#if view.MailURL && !id}
        <details class="calendar-popover calendar-invitation-menu">
          <summary class="calendar-invitation-more" aria-label="More invitation actions" title="More invitation actions"><Icon name="ellipsis-horizontal" class="size-5" /></summary>
          <div class="calendar-popover-menu"><a class="calendar-event-command" href={view.MailURL}><Icon name="envelope" class="size-4 shrink-0" /> Open invitation email</a></div>
        </details>
      {/if}
      <button type="button" class="mail-invite-close" aria-label={view.BackLabel || "Close"} onclick={close}><Icon name="x-mark" class="size-5" /></button>
    </header>
    <div class="mail-invite-scroll">
      <article class="mail-invite-activity">
        {#if view.StatusStrip}
          <div class={["mail-invite-version", view.Cancelled && "is-cancelled"]}>
            <span>{view.StatusStrip}</span>
            {#if view.NewerURL}<a href={view.NewerURL} onclick={id ? (event) => show(event, view.NewerURL) : undefined}>View latest invitation</a>{/if}
          </div>
        {/if}
        <header class="calendar-detail-heading">
          <h2 class="calendar-detail-title">{view.Title}</h2>
          {#if view.IncomingReply?.Label}<p class="mail-invite-meta">{view.IncomingReply.Label}</p>{/if}
          {#if view.PreviousWhen}<p class="mail-invite-meta">Previous <s>{view.PreviousWhen}</s></p>{/if}
          {#if view.When}
            <p class="calendar-detail-time"><Icon name="clock" class="size-4 shrink-0" /><span>{#if view.PreviousWhen}<strong>New</strong> {/if}{view.When}</span></p>
            {#if view.OrigTZ}<p class="mail-invite-meta">Event time zone {view.OrigTZ}</p>{/if}
          {/if}
          {#if view.OrganizerName}<p class="mail-invite-meta">Organized by <span class="text-zinc-200">{view.OrganizerName}</span>{view.OrganizerEmail && view.OrganizerName !== view.OrganizerEmail ? " <" + view.OrganizerEmail + ">" : ""}</p>{/if}
          {#if source || view.Recurrence || view.Scope}
            <p class="calendar-detail-source mail-invite-meta">
              {#if source}<span class="calendar-picker-dot" data-calendar-color={view.CalendarColor}></span>{/if}
              <span>{[source, view.Recurrence, view.Scope === "This occurrence" && !view.ReplySeries ? view.Scope : ""].filter(Boolean).join(" · ")}</span>
            </p>
          {/if}
          {#if view.Conflicts?.length}
            <button type="button" class="mail-invite-conflict-button" aria-haspopup="dialog" onclick={() => sheet = "overlaps"}>
              <Icon name="exclamation-circle" class="size-4 shrink-0" /> Overlaps with {view.Conflicts.length} other {view.Conflicts.length === 1 ? "event" : "events"}
            </button>
          {/if}
        </header>
        {#if view.Location}<dl class="calendar-detail-notes"><div><dt>Location</dt><dd><Location value={view.Location} /></dd></div></dl>{/if}
        {#if view.Description}
          {#if view.LongDescription}
            <details class="mail-invite-description-details"><summary class="calendar-text-action">Description <Icon name="chevron-down" class="size-3" /></summary><p class="mail-invite-description">{view.Description}</p></details>
          {:else}<dl class="calendar-detail-notes"><div><dt>Description</dt><dd class="mail-invite-description">{view.Description}</dd></div></dl>{/if}
        {/if}
        <Guests event={view} guests={view.Attendees ?? []} more={view.MoreAttendees ?? []} count={view.AttendeeCount} />
        {#if view.MoreCount}<p class="mail-invite-meta">+{view.MoreCount} more {view.MoreCount === 1 ? "event" : "events"} in this invitation</p>{/if}
        {#if view.Reminder}<Reminders reminder={view.Reminder} csrf={view.CSRF} revision={view.ReminderRevision} />{/if}
        <footer class="mail-invite-response">
          {#if view.ShowButtons}
            {#if view.NeedsCalendar}
              <p class="mail-invite-meta">Connect a writable calendar to save and respond to this invitation.</p>
              <a class="calendar-control calendar-primary" href="/settings/calendar?connect=1">Connect calendar</a>
            {:else}
              <ReplyForm event={view} invitation busy={pending} {submit} ignore={view.IgnoreAction && !view.Ignored ? ignore : undefined} />
            {/if}
          {:else if view.MyStatus && !view.ReplyDelivery?.State}
            <p class="mail-invite-meta">You {view.MyStatus === "accepted" ? "accepted" : view.MyStatus === "tentative" ? "tentatively accepted" : "declined"} this invitation.</p>
          {/if}
          {#if pending && !sheet}<p class="mail-invite-meta" role="status">Updating invitation…</p>{:else}<ReplyDelivery delivery={view.ReplyDelivery} onsettle={refreshPreview} />{/if}
          {#if view.IgnoreAction && (view.Ignored || view.NeedsCalendar || !view.ShowButtons)}
            <button type="button" class="calendar-action-button calendar-detail-ignore" disabled={pending} onclick={ignore}><Icon name={view.Ignored ? "arrow-uturn-left" : "eye-slash"} class="size-4 shrink-0" /> {view.Ignored ? "Restore invitation" : "Ignore invitation"}</button>
          {/if}
          {#if view.Error || error}<p class="mail-invite-feedback is-error" role="alert">{view.Error || error}</p>{/if}
          {#if view.MissingOccurrence}<a class="mail-invite-link" href={view.ActivityURL} onclick={id ? (event) => show(event, view.ActivityURL) : undefined}>Open series invitation</a>{/if}
        </footer>
        <div class="calendar-invitation-links">
          {#if view.OpenURL}<a href={view.OpenURL}><Icon name="calendar-days" class="size-4 shrink-0" /> Open in Calendar</a>{/if}
          {#if view.CopyURL}<a href={view.CopyURL}><Icon name="calendar-days" class="size-4 shrink-0" /> Open calendar copy</a>{/if}
          {#if view.ForwardFrom}<button type="button" aria-haspopup="dialog" onclick={() => sheet = "forward"}><Icon name="arrow-uturn-right" class="size-4 shrink-0" /> Forward invite</button>{/if}
          {#if view.Copies?.length}<button type="button" aria-haspopup="dialog" onclick={() => sheet = "copy"}><Icon name="calendar-days" class="size-4 shrink-0" /> Save without replying</button>{/if}
          {#if view.EmailOrganizerURL && !view.OrganizerReplyURL}<button type="button" onclick={() => compose(view.EmailOrganizerURL)}><Icon name="paper-airplane" class="size-4 shrink-0" /> Email the organizer</button>{/if}
        </div>
      </article>
    </div>
  </div>
{/snippet}

{#if view}
  {#if standalone}
    <section class="mail-invite-page min-h-0 flex-1"><div class="mail-invite-surface">{@render activity()}</div></section>
  {:else}
    <dialog {@attach modal} class="mail-invite-dialog mail-invite-surface" aria-labelledby={heading} oncancel={cancel}>{@render activity()}</dialog>
  {/if}
  {#if sheet}
    <dialog {@attach modal} class="mail-invite-sheet" aria-labelledby={heading + "-sheet"} oncancel={cancel}>
      <header class="mail-invite-sheet-header">
        <h2 id={heading + "-sheet"}>{sheet === "forward" ? "Forward invitation" : sheet === "copy" ? "Save without replying" : "Overlapping events"}</h2>
        <button type="button" class="mail-invite-close" aria-label="Back to invitation" onclick={close}><Icon name="arrow-left" class="size-5" /></button>
      </header>
      {#if sheet === "forward"}
        <form onsubmit={(event) => submit(view.ForwardAction, formValues(event))}>
          <fieldset class="mail-invite-sheet-body mail-invite-forward-fields" disabled={pending}>
            <div><p class="font-semibold">{view.Title}</p><p class="mail-invite-meta">{view.When}</p></div>
            <label class="mail-invite-forward-field">To
              <input class="workspace-field w-full" name="recipients" type="email" multiple required maxlength="4096" placeholder="name@example.com" value={view.ForwardRecipients} />
              <span class="mail-invite-meta">Separate addresses with commas.</span>
            </label>
            <label class="mail-invite-forward-field">Message (optional)<textarea name="note" rows="2" maxlength="2000" class="workspace-field w-full" value={view.ForwardNote}></textarea></label>
            {#if view.ForwardError || error}<p class="mail-invite-feedback is-error" role="alert">{view.ForwardError || error}</p>{/if}
            <footer class="mail-invite-sheet-footer"><button type="submit" class="mail-invite-button mail-invite-primary workspace-field"><Icon name="paper-airplane" class="size-4 shrink-0" /> {pending ? "Queueing forward…" : "Forward invite"}</button></footer>
          </fieldset>
        </form>
      {:else if sheet === "copy"}
        <form onsubmit={(event) => submit(view.CopyAction, formValues(event))}>
          <fieldset class="mail-invite-sheet-body mail-invite-copy-fields" disabled={pending}>
            <p class="mail-invite-meta">Save an independent copy. The organizer won’t receive a response, and the copy won’t track future changes.</p>
            <label class="calendar-field">Calendar
              <select class="workspace-field" name="calendar" required value={view.CopyDefault || view.Copies?.[0]?.id}>
                {#each view.Copies ?? [] as source}<option value={source.id}>{source.name}</option>{/each}
              </select>
            </label>
            {#if view.CopyError || error}<p class="mail-invite-feedback is-error" role="alert">{view.CopyError || error}</p>{/if}
            <footer class="mail-invite-sheet-footer"><button type="submit" class="mail-invite-button mail-invite-primary workspace-field"><Icon name="check" class="size-4 shrink-0" /> {pending ? "Saving copy…" : "Save copy"}</button></footer>
          </fieldset>
        </form>
      {:else}
        <div class="mail-invite-sheet-body">
          {#if conflict}
            <section class="mail-invite-overlap-detail">
              <div><h3>{conflict.Title}</h3><p class="mail-invite-time">{conflict.When}</p></div>
              <dl class="mail-invite-facts">
                {#if conflict.Location}<div><dt>Location</dt><dd><Location value={conflict.Location} /></dd></div>{/if}
                {#if conflict.Organizer}<div><dt>Organizer</dt><dd>{conflict.Organizer}</dd></div>{/if}
              </dl>
              {#if conflict.Description}<p class="mail-invite-description">{conflict.Description}</p>{/if}
              <div class="mail-invite-links"><button type="button" class="mail-invite-link" onclick={() => conflict = null}>All overlaps</button><a href={conflict.URL} class="mail-invite-link">Open in Calendar</a></div>
            </section>
          {:else}
            <ul class="mail-invite-conflict-list">
              {#each view.Conflicts ?? [] as item}
                <li><button type="button" class="mail-invite-conflict" onclick={() => conflict = item}>
                  <span class="calendar-picker-dot" data-calendar-color={item.Color}></span>
                  <span class="min-w-0"><strong>{item.Title}</strong><span class="mail-invite-meta block">{item.When}{item.Calendar ? " · " + item.Calendar : ""}</span>{#if item.Location}<span class="mail-invite-meta block">{item.Location}</span>{/if}</span>
                  <Icon name="chevron-right" class="ml-auto size-4 shrink-0" />
                </button></li>
              {/each}
            </ul>
          {/if}
        </div>
      {/if}
    </dialog>
  {/if}
{:else if standalone}
  <div class="calendar-feedback" role={error ? "alert" : "status"}>{error || "Loading invitation…"}</div>
{/if}
