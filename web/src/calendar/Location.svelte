<script>
  import Icon from "../Icon.svelte";
  import { locationLink } from "./calendar.js";
  let { value } = $props();
  let href = $derived(locationLink(value));
</script>

{#if href}<a class="calendar-location-link" href={href} target="_blank" rel="noopener noreferrer">{value} <Icon name="link" class="inline size-3" /></a>{:else}{value}{/if}
