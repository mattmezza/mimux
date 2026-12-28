<script>
  import Icon from "../Icon.svelte";
  import EmptyState from "../EmptyState.svelte";
  import { calendarPath } from "./calendar.js";
  import Status from "./Status.svelte";
  let { view, submit, busy, toggleSidebar } = $props();
  let invitations = $derived(view.Invitations);
  const delivery = { pending: "Reply queued", failed: "Reply delivery failed", uncertain: "Delivery unconfirmed" };
</script>

<header class="calendar-invitations-heading">
  <button type="button" class="calendar-control calendar-icon workspace-field" onclick={toggleSidebar} aria-label="Toggle calendar list" title="Toggle calendar list"><Icon name="bars-3" class="size-4" /></button>
  <a class="calendar-control calendar-icon" href={view.ScheduleURL} aria-label="Back to Calendar" title="Back to Calendar"><Icon name="arrow-left" class="size-5" /></a>
  <h1>Invitations</h1>
</header>
<div class="calendar-invitation-tabs-bar">
  <nav class="calendar-invitation-tabs" aria-label="Invitation status">
    {#each invitations.Tabs ?? [] as tab}
      <a href={tab.URL} aria-current={tab.Selected ? "page" : undefined}><span>{tab.Label}</span>{#if tab.Count}<span class="calendar-count calendar-invitation-tab-count" aria-label={tab.Count + " invitations"}>{tab.Count}</span>{/if}</a>
    {/each}
  </nav>
</div>
<div class="calendar-invitations-content">
  <div class="calendar-invitations-scroll">
    <section aria-label={invitations.ActiveLabel} class={['calendar-invitation-group', !invitations.Rows?.length && 'flex min-h-full']}>
      {#if invitations.Rows?.length}
        <ul class="calendar-invitation-rows">
          {#each invitations.Rows as row}
            <li class="calendar-invitation-item">
              <a class="calendar-invitation-row" href={row.URL}>
                <span class="calendar-invitation-date" aria-hidden="true"><span>{row.Month}</span><strong>{row.Day}</strong></span>
                <span class="calendar-invitation-info">
                  <strong>{row.title}</strong><span>{row.When}</span>
                  {#if row.organizer}<small>{row.organizer_name || row.organizer}</small>{/if}
                  {#if row.Calendar.name || row.Origin.Account}
                    <span class="calendar-invitation-badges">
                      {#if row.Calendar.name}
                        <span class="calendar-invitation-source" title={row.Calendar.name}>
                          <span class="calendar-source-dot" data-calendar-color={row.Calendar.Color}></span>
                          {#if row.MailActivity && row.ToggleURL && row.Calendar.writable}<small>If accepted</small>{/if}<span>{row.Calendar.name}</span>
                        </span>
                      {/if}
                      {#if row.Origin.Account}<span class="calendar-invitation-source calendar-origin" style:--origin-color={row.Origin.Color}>{row.Origin.Label}</span>{/if}
                    </span>
                  {/if}
                </span>
                <span class="calendar-invitation-row-status">
                  <Status status={row.StatusKey} label={row.Status} />
                  {#if delivery[row.schedule_status]}<small>{delivery[row.schedule_status]}</small>{/if}
                </span>
                <Icon name="chevron-right" class="calendar-invitation-chevron size-4 shrink-0" />
              </a>
              {#if row.ToggleURL}
                <div class="calendar-invitation-toggle">
                  <button class="calendar-invitation-toggle-button" type="button" disabled={busy} aria-label={(row.Ignored ? "Restore " : "Ignore ") + row.title}
                    onclick={() => submit(row.ToggleURL, { ignored: row.Ignored ? "0" : "1", ...(row.MailActivity ? {} : { revision: row.revision }) })}>{row.Ignored ? "Restore" : "Ignore"}</button>
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      {:else if !view.Error}
        {#if view.Query.Filtered}
          <EmptyState icon="funnel" title="No invitations for these calendars" description="Try including invitations from your other calendars.">
            <a class="calendar-control" href={calendarPath(view.BackURL, { filter: null, source: null, page: null })}>Show all calendars</a>
          </EmptyState>
        {:else if view.Query.InvitationTab === "ignored"}
          <EmptyState icon="archive-box" title="No ignored invitations" description="You can restore an ignored invitation from this tab." />
        {:else if view.Query.InvitationTab === "responded"}
          <EmptyState icon="arrow-uturn-left" title="No responses yet" description="Invitations you’ve accepted, tentatively accepted, or declined appear here." />
        {:else}
          <EmptyState icon="check-circle" title="You’re all caught up" description="Invitations that need your response will appear here." />
        {/if}
      {/if}
    </section>
  </div>
  {#if invitations.Pages > 1}
    <div class="calendar-invitation-pagination-bar">
      <nav class="calendar-invitation-pagination" aria-label="Invitation pages">
        {#if invitations.PreviousURL}<a href={invitations.PreviousURL} rel="prev" class="calendar-control" aria-label="Previous page"><Icon name="chevron-left" class="size-4 shrink-0" /> Previous</a>{/if}
        <span data-calendar-invitation-page-status>Page {invitations.Page} of {invitations.Pages}</span>
        {#if invitations.NextURL}<a href={invitations.NextURL} rel="next" class="calendar-control" aria-label="Next page">Next <Icon name="chevron-right" class="size-4 shrink-0" /></a>{/if}
      </nav>
    </div>
  {/if}
</div>
