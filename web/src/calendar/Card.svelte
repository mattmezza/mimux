<script>
  import Icon from "../Icon.svelte";
  import { locationLink, statusIcons } from "./calendar.js";

  let { card, kind } = $props();
  let link = $derived(locationLink(card.location));
  let label = $derived([card.title, card.Time, card.CalendarName, card.Status].filter(Boolean).join(", "));
</script>

<div class={kind === "time" ? "calendar-time-event" : kind === "month" ? "calendar-month-event" : "calendar-all-day-event"}
  style={kind === "time" ? card.Style : undefined}
  data-calendar-color={card.Color} data-calendar-rsvp={card.StatusKey || undefined}
  data-calendar-past={card.EndTiming.Past ? "" : undefined} data-calendar-ends-at={Date.parse(card.EndTiming.At)}
  data-calendar-grid-edit={card.GridEditURL || undefined} data-calendar-revision={card.revision}
  data-calendar-start={card.GridStart} data-calendar-end={card.GridEnd}
  data-calendar-notifies-guests={card.GridEditURL && card.provider_schedules && card.attendees?.length ? "" : undefined}>
  <a class="calendar-card-open" draggable="false" href={card.DetailURL} aria-current={card.Selected ? "true" : undefined} aria-label={label} title={label}>
    <span class="calendar-card-heading">{#if card.StatusKey}<Icon name={statusIcons[card.StatusKey] || "clock"} class="calendar-status-icon" />{/if}<strong>{card.title}</strong></span>
  </a>
  {#if card.ActionURL}<a class="calendar-card-action" href={card.ActionURL} data-calendar-event-actions aria-label={"Actions for " + card.title} title="Event actions"><Icon name="ellipsis-horizontal" class="size-4" /></a>{/if}
  {#if kind === "time"}
    <span class="calendar-card-time">{card.Time}</span>
    {#if card.Status}<span class="calendar-card-status">{card.Status}</span>{/if}
    {#if card.location || card.description}
      <div class="calendar-card-extra">
        {#if link}<a class="calendar-card-location calendar-card-link" data-calendar-location-link href={link} target="_blank" rel="noopener noreferrer" title={card.location}><Icon name="link" class="size-3" />{card.location}</a>
        {:else if card.location}<span class="calendar-card-location">{card.location}</span>{/if}
        {#if card.description}<p class="calendar-card-description">{card.description}</p>{/if}
      </div>
    {/if}
  {:else if link}
    <a class="calendar-card-compact-link calendar-card-link" data-calendar-location-link href={link} target="_blank" rel="noopener noreferrer" title={card.location} aria-label={"Open location for " + card.title}><Icon name="link" class="size-3" /></a>
  {/if}
  {#if card.GridEditURL && kind !== "month"}
    {#if card.ResizeStart}<span class="calendar-resize-grip" data-calendar-resize="start" aria-hidden="true"></span>{/if}
    {#if card.ResizeEnd}<span class="calendar-resize-grip" data-calendar-resize="end" aria-hidden="true"></span>{/if}
  {/if}
</div>
