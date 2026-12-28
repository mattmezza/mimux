<script>
  import Icon from "../Icon.svelte";
  import Modal from "./Modal.svelte";

  let { view, close, submit, busy = false } = $props();
  let event = $derived(view.Event);
  let scope = $derived(event?.Scope.Single ? "occurrence" : event?.recurring ? "entire series" : "event");
  let notify = $derived(event?.CanNotifyCancellation);
  let label = $derived((notify ? "Cancel " : "Remove ") + scope);

  function remove(notifyGuests) {
    submit(event.RemoveURL, { revision: event.revision, notify: notifyGuests ? "1" : "0" });
  }
</script>

<Modal title={event?.ConfirmRemove ? label : "Cancellation unavailable"} {close} class="calendar-removal-dialog">
  {#if view.Error}<p class="calendar-feedback calendar-error" role="alert">{view.Error}</p>{/if}
  {#if event?.ConfirmRemove}
    <div class="calendar-dialog-content calendar-removal-summary">
      <h3>{event.title}</h3>
      {#if scope !== "entire series"}<p class="calendar-detail-time"><Icon name="clock" class="size-4 shrink-0" /><span>{event.Time}</span></p>{/if}
      <p>{notify ? `Cancellation emails will be sent to invitees for ${scope === "entire series" ? "the " : "this "}${scope}.` : scope === "entire series" ? "Remove all occurrences in the series." : scope === "occurrence" ? "Remove just this occurrence." : "Remove this event from the calendar."}</p>
    </div>
  {/if}
  {#snippet footer()}
    <footer class="calendar-dialog-footer">
      <button class="calendar-control" type="button" onclick={close}><Icon name="arrow-uturn-left" class="size-4 shrink-0" /> {event?.ConfirmRemove ? "Keep event" : "Go back"}</button>
      {#if event?.ConfirmRemove}
        {#if !(event.provider_schedules && notify)}
          <button class="calendar-control {notify ? 'calendar-danger' : 'calendar-danger-primary'}" type="button" onclick={() => remove(false)} disabled={busy}><Icon name="trash" class="size-4 shrink-0" /> {notify ? "Remove without emailing" : label}</button>
        {/if}
        {#if notify}
          <button class="calendar-control calendar-danger-primary" type="button" onclick={() => remove(true)} disabled={busy}><Icon name="envelope" class="size-4 shrink-0" /> Cancel and email invitees</button>
        {/if}
      {/if}
    </footer>
  {/snippet}
</Modal>
