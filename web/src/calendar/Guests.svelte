<script>
  import { compose, toast } from "../api.js";
  import Icon from "../Icon.svelte";
  import { statusIcons } from "./calendar.js";

  let { event, guests = [], more = [], count = guests.length } = $props();
  let expanded = $state(false);
  const statuses = { accepted: "Accepted", tentative: "Maybe", declined: "Declined", delegated: "Delegated" };

  async function copy() {
    try {
      await navigator.clipboard.writeText(event.InviteeEmails);
      toast("Invitee emails copied.");
    } catch {
      toast("Couldn’t copy invitee emails.");
    }
  }
</script>

{#if count}
  <div class="calendar-detail-invitees">
    <details>
      <summary class="font-medium text-zinc-200">Invitees · {count} <Icon name="chevron-down" class="size-3" /></summary>
      <ul class="mail-invite-guests-list">
        {#each (expanded ? [...guests, ...more] : guests) as guest}
          <li>
            <span class="min-w-0">
              {#if guest.Name && guest.Name !== guest.Email}{guest.Name}<span class="mail-invite-meta block">{guest.Email}</span>{:else}{guest.Email}{/if}
            </span>
            <span class="calendar-invitee-status flex shrink-0 items-center" data-rsvp-response={guest.Response || undefined} title={statuses[guest.Response]}>
              {#if guest.Response}
                <Icon name={statusIcons[guest.Response] || "clock"} class="calendar-status-icon" /><span class="sr-only">{statuses[guest.Response]}</span>
              {:else}
                <span class="text-xs text-zinc-400">No response</span>
              {/if}
            </span>
          </li>
        {/each}
      </ul>
      {#if more.length}
        <button type="button" class="mail-invite-link" onclick={() => expanded = !expanded} aria-expanded={expanded}>{expanded ? "Show fewer" : `Show ${more.length} more`}</button>
      {/if}
    </details>
    <div class="calendar-invitee-actions">
      {#if event.InviteeEmails}<button type="button" class="workspace-field" title="Copy invitee emails" aria-label="Copy invitee emails" onclick={copy}><Icon name="document-duplicate" class="size-4" /></button>{/if}
      {#if event.InviteeReplyURL}<button type="button" class="workspace-field" title="Reply all by email" aria-label="Reply all by email" onclick={() => compose(event.InviteeReplyURL)}><Icon name="reply-all" class="size-4" /></button>{/if}
      {#if event.OrganizerReplyURL}<button type="button" class="workspace-field" title="Reply to organizer by email" aria-label="Reply to organizer by email" onclick={() => compose(event.OrganizerReplyURL)}><Icon name="arrow-uturn-left" class="size-4" /></button>{/if}
    </div>
  </div>
{/if}
