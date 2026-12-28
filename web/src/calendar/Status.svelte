<script>
  import Icon from "../Icon.svelte";
  import { statusIcons } from "./calendar.js";

  let { status = "", label = "", class: className = "" } = $props();
</script>

<span class="calendar-status-pill {className}" data-calendar-rsvp={status || undefined}>
  <Icon name={statusIcons[status] || "clock"} class="calendar-status-icon" />{label}
</span>
