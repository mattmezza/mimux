<script>
  import Icon from "../Icon.svelte";
  import { formValues } from "./calendar.js";

  let { event, invitation = false, busy = false, submit, ignore } = $props();
  let noteEnabled = $state(false);
  let options = $derived(event.ReplyOptions || {});
  let senders = $derived(options.Senders ?? []);
  let calendars = $derived(options.Calendars ?? []);
  let response = $derived(invitation ? event.MyStatus : event.response);
  let occurrence = $derived(invitation ? event.ReplyOccurrence : event.ScopeOccurrence?.ReplyRevision);
  let series = $derived(invitation ? event.ReplySeries : event.ScopeSeries?.ReplyRevision);
  let scoped = $derived(occurrence && series);
  let suffix = $derived(invitation ? "" : occurrence ? ":occurrence" : series ? ":series" : "");

  $effect(() => { noteEnabled = !!event.ResponseNoteEnabled; });
</script>

<form class="calendar-rsvp" aria-label="Respond to invitation"
  onsubmit={(e) => submit(invitation ? event.RSVPAction : event.RespondURL, formValues(e))}>
  <fieldset disabled={busy} class="min-w-0 space-y-3">
    {#if invitation}
      {#if occurrence}<input type="hidden" name="reply_occurrence" value={occurrence} />{/if}
      {#if calendars.length > 1}
        <label class="calendar-field">Calendar for Accept or Maybe
          <select class="workspace-field" name="reply_calendar" value={options.CalendarID || calendars[0]?.id}>
            {#each calendars as calendar}<option value={calendar.id}>{calendar.name}</option>{/each}
          </select>
        </label>
      {:else if calendars.length === 1}<input type="hidden" name="reply_calendar" value={calendars[0].id} />{/if}
    {:else}
      <input type="hidden" name="revision" value={event.revision} />
      {#if occurrence}<input type="hidden" name="occurrence_revision" value={occurrence} />{/if}
      {#if series}<input type="hidden" name="series_revision" value={series} />{/if}
    {/if}
    <input type="hidden" name="note_toggle" value="1" />
    <div class="calendar-rsvp-controls">
      {#if senders.length}
        <label class="flex min-w-0 items-center gap-2 text-xs">Reply from
          <select class="workspace-field min-w-0" name="reply_from" value={senders.find((sender) => sender.Address === options.From)?.Address ?? senders[0].Address}>
            {#each senders as sender}<option value={sender.Address}>{sender.Address}</option>{/each}
          </select>
        </label>
      {/if}
      <label class="calendar-check calendar-rsvp-message"><input type="checkbox" name="note_enabled" value="1" bind:checked={noteEnabled} /> Add message</label>
    </div>
    {#if noteEnabled}
      <label class="calendar-field"><span class="sr-only">Message to the organizer</span><textarea class="workspace-field" name="note" rows="2" maxlength="2000" placeholder="Message to the organizer (optional)" value={event.ResponseNote}></textarea></label>
    {/if}
    <div class={["calendar-rsvp-buttons calendar-detail-rsvp-buttons", ignore && "calendar-detail-rsvp-ignore"]}>
      {#each [{ label: "Accept", value: "accepted", icon: "check" }, { label: "Maybe", value: "tentative", icon: "question-mark-circle" }, { label: "Decline", value: "declined", icon: "x-mark" }] as option}
        {#if scoped}
          <details class="calendar-popover calendar-detail-menu">
            <summary data-rsvp-response={option.value} class="calendar-action-button workspace-field"><Icon name={option.icon} class="size-4 shrink-0" /> {option.label}<Icon name="chevron-down" class="size-3" /></summary>
            <div class="calendar-popover-menu">
              <button type="submit" name="response" value={option.value + ":occurrence"} class="calendar-event-command">{invitation && event.Scope === "Entire series" ? "First occurrence" : "This occurrence"}</button>
              <button type="submit" name="response" value={option.value + ":series"} class="calendar-event-command">Entire series</button>
            </div>
          </details>
        {:else}
          <button type="submit" name="response" value={option.value + suffix} data-rsvp-response={option.value} class="calendar-action-button workspace-field" aria-pressed={response === option.value}>
            <Icon name={option.icon} class="size-4 shrink-0" /> {option.label}
          </button>
        {/if}
      {/each}
      {#if ignore}<button type="button" class="calendar-action-button calendar-detail-ignore" aria-label="Ignore invitation" title="Ignore without sending a reply" onclick={ignore}><Icon name="eye-slash" class="size-4 shrink-0" /> Ignore</button>{/if}
    </div>
  </fieldset>
</form>
