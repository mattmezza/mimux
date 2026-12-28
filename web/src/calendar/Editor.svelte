<script>
  import Icon from "../Icon.svelte";
  import Modal from "./Modal.svelte";
  import Recurrence from "./Recurrence.svelte";
  import Reminders from "./Reminders.svelte";
  import SuggestField from "./SuggestField.svelte";
  import { formValues } from "./calendar.js";

  let { view, csrf, submit, close, remove, busy = false } = $props();
  let editor = $derived(view.Editor);
  let sources = $derived(view.Sources ?? []);
  let source = $derived(sources.find((item) => item.id === editor.CalendarID));
  let identities = $derived(view.Identities ?? []);
  let allDay = $state(false);
  let zone = $state("");
  let attendees = $state("");
  let dirty = $state(false);
  let savingReminders = $state(false);
  let canNotify = $derived((identities.length || editor.ProviderSchedules) && (attendees.trim() || editor.HasExistingGuests));

  $effect(() => {
    allDay = editor.AllDay;
    zone = editor.TimeZone;
    attendees = editor.Attendees;
  });

  function leave() {
    if (!busy && (!dirty || confirm("Discard your unsaved calendar changes?"))) close();
  }

  function beforeUnload(event) {
    if (dirty && !busy) {
      event.preventDefault();
      event.returnValue = "";
    }
  }

  function scopeLabel(value) {
    return value.Scope.Single ? "occurrence" : value.Recurring ? "entire series" : "event";
  }
</script>

<svelte:window onbeforeunload={beforeUnload} />

<Modal title={editor.Editing ? "Edit " + scopeLabel(editor) : "New event"} close={leave} class="calendar-editor-dialog">
  {#if view.Error}<p class="calendar-feedback calendar-error" role="alert">{view.Error}</p>{/if}
  {#if editor.Editing || view.CanCreate}
    {#if editor.Scope.OccurrenceURL && editor.Scope.SeriesURL}
      <nav class="calendar-event-scope mx-4 my-2" aria-label="Recurring event scope">
        <a class="calendar-scope-choice" href={editor.Scope.OccurrenceURL} aria-current={editor.Scope.Single ? "page" : undefined}>This occurrence</a>
        <a class="calendar-scope-choice" href={editor.Scope.SeriesURL} aria-current={!editor.Scope.Single ? "page" : undefined}>Entire series</a>
      </nav>
    {/if}
    <form class="calendar-form" oninput={() => dirty = true} onsubmit={(event) => submit(editor.Action, formValues(event))}>
      {#if editor.Editing}<input type="hidden" name="revision" value={editor.Revision} />{/if}
      <div class="calendar-dialog-content calendar-editor-fields">
        <label class="calendar-field">Title<input class="workspace-field" required name="title" value={editor.Title} placeholder="e.g. Team check-in" maxlength="512" /></label>
        <div class="calendar-editor-meta">
          {#if editor.Editing && !editor.CanMove}
            <div class="calendar-edit-source"><span>Calendar</span><strong class="calendar-picker-choice"><span class="calendar-source-dot" data-calendar-color={source?.Color}></span>{source?.name}</strong></div>
          {:else}
            <label class="calendar-field">Calendar
              <select class="workspace-field" name="calendar" required value={editor.CalendarID}>
                {#each sources.filter((source) => source.CanAdd || source.id === editor.OriginalCalendarID) as source}<option value={source.id}>{source.name}</option>{/each}
              </select>
            </label>
          {/if}
          <label class="calendar-check"><input type="checkbox" name="all_day" value="1" bind:checked={allDay} /> All day</label>
        </div>
        <div class="calendar-time-fields">
          <fieldset class="calendar-form-row">
            <legend class="sr-only">Start</legend>
            <label class="calendar-field">Start date<input class="workspace-field" required type="date" name="start_date" value={editor.StartDate} /></label>
            <label class="calendar-field" hidden={allDay}>Start time<input class="workspace-field" type="time" name="start_time" value={editor.StartTime} required={!allDay} /></label>
          </fieldset>
          <fieldset class="calendar-form-row">
            <legend class="sr-only">End</legend>
            <label class="calendar-field">{allDay ? "Last day" : "End date"}<input class="workspace-field" required type="date" name="end_date" value={editor.EndDate} /></label>
            <label class="calendar-field" hidden={allDay}>End time<input class="workspace-field" type="time" name="end_time" value={editor.EndTime} required={!allDay} /></label>
          </fieldset>
        </div>
        {#if !editor.Scope.Single}<Recurrence repeat={editor.Repeat} />{/if}
        <details class="calendar-editor-option" hidden={allDay}>
          <summary><span class="text-zinc-400">Times in <strong>{zone.trim() || view.TimeZone}</strong></span><span class="calendar-text-action">Change</span></summary>
          <SuggestField name="timezone" label="Time zone" bind:value={zone} placeholder={view.TimeZone} />
        </details>
        <label class="calendar-field">Description<textarea class="workspace-field" name="description" rows="2" placeholder="Add notes for this event" value={editor.Description}></textarea></label>
        <details class="calendar-editor-option" open={!!editor.Location}>
          <summary><span class="calendar-text-action">{editor.Location ? "Location or link" : "Add a location or link"}</span></summary>
          <label class="calendar-field"><span class="sr-only">Location or link</span><input class="workspace-field" name="location" value={editor.Location} placeholder="Add a place or meeting link" /></label>
        </details>
        {#if editor.Reminder?.Available}<Reminders reminder={editor.Reminder} {csrf} revision={editor.Revision} editor onbusy={(saving) => savingReminders = saving} />{/if}
        <SuggestField name="attendees" label="Invitees" bind:value={attendees} placeholder="Add names or email addresses" addresses />
        <p class="text-xs text-zinc-500">Separate email addresses with commas.</p>
        {#if editor.IdentityLocked}
          {#if canNotify}<p class="text-sm text-zinc-300">Organizer · {editor.OrganizerLabel || editor.Identity}</p>{/if}
          <input type="hidden" name="identity" value={editor.Identity} />
        {:else if identities.length}
          <label class="calendar-field" hidden={!canNotify}>Send invitations as
            <select class="workspace-field" name="identity" value={editor.Identity}>
              <option value="">Choose a mail address</option>
              {#each identities as identity}<option value={identity.Address}>{identity.Address}{identity.Label ? " · " + identity.Label : ""}</option>{/each}
            </select>
          </label>
        {/if}
      </div>
      <footer class="calendar-dialog-footer calendar-editor-footer">
        {#if !(editor.ProviderSchedules && editor.HasExistingGuests)}
          <button type="submit" name="notify" value="0" disabled={busy || savingReminders} class={["calendar-control", !canNotify && "calendar-primary"]}>
            <Icon name="check" class="size-4 shrink-0" /> {canNotify ? "Save draft" : "Save event"}
          </button>
        {/if}
        {#if editor.RemoveURL}
          <button type="button" class="calendar-control calendar-danger" onclick={() => remove(editor.RemoveURL)} disabled={busy}>
            <Icon name={editor.CanNotifyCancellation ? "x-circle" : "trash"} class="size-4 shrink-0" /> {editor.CanNotifyCancellation ? "Cancel" : "Remove"} {scopeLabel(editor)}
          </button>
        {/if}
        {#if canNotify}
          <button type="submit" name="notify" value="1" class="calendar-control calendar-primary" disabled={busy || savingReminders}>
            <Icon name="paper-airplane" class="size-4 shrink-0" /> {editor.HasExistingGuests ? "Save and notify invitees" : "Save and send invitations"}
          </button>
        {/if}
      </footer>
    </form>
  {:else}
    <div class="calendar-dialog-content space-y-3">
      <p>Connect a writable calendar to add events.</p>
      <a href="/settings/calendar?connect=1" class="calendar-control calendar-primary">Connect calendar</a>
    </div>
  {/if}
</Modal>
