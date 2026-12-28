<script>
  import Icon from "../Icon.svelte";
  import { modal } from "./calendar.js";

  let { title, close, children, footer, headingAside, closeButton = true, class: className = "" } = $props();
  const heading = $props.id();

  function cancel(event) {
    event.preventDefault();
    close();
  }
</script>

<dialog {@attach modal} class="calendar-dialog {className}" aria-labelledby={heading} oncancel={cancel}>
  <div class="calendar-dialog-frame">
    <header class="calendar-dialog-header">
      <h2 id={heading}>{title}</h2>
      {@render headingAside?.()}
      {#if closeButton}<button class="calendar-dialog-back" type="button" aria-label="Close" onclick={close}><Icon name="x-mark" class="size-5" /></button>{/if}
    </header>
    {@render children()}
    {@render footer?.()}
  </div>
</dialog>
