<script>
  import Icon from "../Icon.svelte";
  import Modal from "./Modal.svelte";
  import Location from "./Location.svelte";
  import Status from "./Status.svelte";
  import Guests from "./Guests.svelte";
  import Reminders from "./Reminders.svelte";
  import ReplyForm from "./ReplyForm.svelte";
  import ReplyDelivery from "./ReplyDelivery.svelte";

  let { view, csrf, close, submit, remove, busy = false } = $props();
  let event = $derived(view.Event);
  let canNotify = $derived(event?.can_edit && !event.cancelled && event.attendees?.length
    && (event.mail_account || event.provider_schedules) && !["pending", "uncertain"].includes(event.schedule_status));

  function ignore() {
    submit(event.IgnoreURL, { revision: event.IgnoreRevision });
  }
</script>

{#snippet manage(label, icon, instance, series, fallback, danger = false)}
  {#if instance && series}
    <details class="calendar-popover calendar-detail-menu">
      <summary class="workspace-field calendar-action-button"><Icon name={icon} class="size-4 shrink-0" /> {label}<Icon name="chevron-down" class="size-3" /></summary>
      <div class="calendar-popover-menu">
        {#if danger}
          <button type="button" class="calendar-event-command" onclick={() => remove(instance)}>{label} this occurrence</button>
          <button type="button" class="calendar-event-command" onclick={() => remove(series)}>{label} entire series</button>
        {:else}
          <a class="calendar-event-command" href={instance}>{label} this occurrence</a>
          <a class="calendar-event-command" href={series}>{label} entire series</a>
        {/if}
      </div>
    </details>
  {:else if instance || series || fallback}
    {const href = $derived(instance || series || fallback)}
    {#if danger}
      <button type="button" class="workspace-field calendar-action-button" onclick={() => remove(href)}><Icon name={icon} class="size-4 shrink-0 text-red-400" /> {label}</button>
    {:else}
      <a class="workspace-field calendar-action-button" {href}><Icon name={icon} class="size-4 shrink-0" /> {label}</a>
    {/if}
  {/if}
{/snippet}

<Modal title={event?.Actions ? "Event actions" : "Event details"} {close}
  class={event?.Actions ? "calendar-event-actions-dialog" : "calendar-event-details-dialog"}>
  {#if view.Error}<p class="calendar-feedback calendar-error" role="alert">{view.Error}</p>{/if}
  {#if event}
    <div class="calendar-dialog-content">
      <article class="calendar-event-detail">
        <header class="calendar-detail-heading" data-calendar-color={event.Color}>
          <h3 class="calendar-detail-title">{event.title}</h3>
          <p class="calendar-detail-time"><Icon name="clock" class="size-4 shrink-0" /><span>{event.Time}</span></p>
          {#if event.organizer}<p class="mail-invite-meta">Organized by <span class="text-zinc-200">{event.OrganizerLabel}</span>{!event.SharedOrganizer && event.OrganizerLabel !== event.organizer ? " <" + event.organizer + ">" : ""}</p>{/if}
          <div class="calendar-detail-source flex-wrap text-xs text-zinc-400">
            {#if event.Origin?.Account}<span class="calendar-origin" style:--origin-color={event.Origin.Color}>{event.Origin.Label}</span>{/if}
            <span class="inline-flex min-w-0 items-center gap-1.5"><span class="calendar-source-dot"></span>
              <span>{[event.CalendarName, event.ReadOnly ? "Read-only" : "", event.RecurrenceSummary].filter(Boolean).join(" · ")}</span>
            </span>
          </div>
        </header>
        {#if event.Actions && event.Scope.OccurrenceURL && event.Scope.SeriesURL}
          <nav class="calendar-event-scope" aria-label="Recurring event scope">
            <a class="calendar-scope-choice" href={event.Scope.OccurrenceURL} aria-current={event.Scope.Single ? "page" : undefined}>This occurrence</a>
            <a class="calendar-scope-choice" href={event.Scope.SeriesURL} aria-current={!event.Scope.Single ? "page" : undefined}>Entire series</a>
          </nav>
        {/if}
        {#if event.Status && (event.Actions || event.StatusKey !== "needs-action") && !event.ReplyDelivery.State}<Status status={event.StatusKey} label={event.Status} />{/if}
        {#if !event.ReplyDelivery.State}
          {#if event.schedule_status === "pending"}<p class="text-xs text-zinc-400">Invitation delivery pending.</p>
          {:else if event.schedule_status === "failed"}<p class="text-xs text-amber-300">Invitation delivery incomplete.</p>
          {:else if event.schedule_status === "uncertain"}<p class="text-xs text-amber-300">The mail server may have accepted the invitation. Delivery could not be confirmed.</p>{/if}
        {/if}
        {#if !event.Actions}
          {#if event.location || event.description}
            <dl class="calendar-detail-notes">
              {#if event.location}<div><dt>Location</dt><dd><Location value={event.location} /></dd></div>{/if}
              {#if event.description}<div><dt>Description</dt><dd class="whitespace-pre-wrap">{event.description}</dd></div>{/if}
            </dl>
          {/if}
          <Guests {event} guests={event.Guests ?? []} count={event.attendees?.length ?? 0} />
          {#if event.Reminder}<Reminders reminder={event.Reminder} {csrf} revision={event.revision} />{/if}
        {/if}
        {#if event.can_respond && !event.cancelled}
          <ReplyForm {event} {busy} {submit} ignore={event.IgnoreURL ? ignore : undefined} />
        {:else if event.IgnoreURL}
          <button type="button" class="calendar-action-button calendar-detail-ignore" disabled={busy} onclick={ignore}><Icon name="eye-slash" class="size-4 shrink-0" /> Ignore invitation</button>
        {/if}
        <ReplyDelivery delivery={event.ReplyDelivery} />
        {#if event.EventDecline.URL || event.SeriesDecline.URL}
          <div class="calendar-actions">
            {#each [event.EventDecline, event.SeriesDecline].filter((action) => action.URL) as action}
              <button type="button" class="calendar-event-command" disabled={busy}
                onclick={() => submit(action.URL, { revision: action.Revision, hidden: action.Hidden ? "0" : "1" })}>
                <Icon name={action.Hidden ? "arrow-uturn-left" : "eye-slash"} class="size-4 shrink-0" />
                {action.Hidden ? `Show ${action.Scope === "event" ? "" : action.Scope + " "}on calendar` : `Hide ${action.Scope === "event" ? "" : action.Scope + " "}from calendar`}
              </button>
            {/each}
          </div>
        {/if}
        {#if event.Actions}
          <footer class="calendar-detail-actions">
            <a class="calendar-event-command" href={event.DetailURL}><Icon name="document-text" class="size-4 shrink-0" /> Event details</a>
            {#if event.can_edit}<a class="calendar-event-command calendar-event-command-primary" href={event.EditURL}><Icon name="pencil-square" class="size-4 shrink-0" /> {event.Scope.Single ? "Edit occurrence" : event.recurring ? "Edit series" : "Edit event"}</a>{/if}
            {#if canNotify}
              <button class="calendar-event-command" type="button" disabled={busy} onclick={() => submit(event.NotifyURL, { revision: event.revision })}>
                <Icon name="paper-airplane" class="size-4 shrink-0" /> {event.schedule_status === "failed" ? "Retry invitations" : event.schedule_status === "sent" ? "Send update" : "Send invitations"}
              </button>
            {/if}
            {#if event.MailURL}<a class="calendar-event-command" href={event.MailURL}><Icon name="envelope" class="size-4 shrink-0" /> View invitation email</a>{/if}
            {#if event.can_delete}<button class="calendar-event-command calendar-event-command-danger" type="button" onclick={() => remove(event.RemoveURL)}><Icon name="trash" class="size-4 shrink-0" /> {event.CanNotifyCancellation ? "Cancel" : "Remove"} {event.Scope.Single ? "occurrence" : event.recurring ? "entire series" : "event"}</button>{/if}
          </footer>
        {:else}
          <footer class="calendar-detail-actions calendar-detail-manage">
            {@render manage("Edit", "pencil-square", event.ScopeOccurrence.EditURL, event.ScopeSeries.EditURL, event.can_edit && event.EditURL)}
            {@render manage("Cancel", "x-circle", event.ScopeOccurrence.RemoveURL, event.ScopeSeries.RemoveURL, event.can_edit && event.can_delete && event.RemoveURL, true)}
          </footer>
        {/if}
      </article>
    </div>
  {/if}
</Modal>
