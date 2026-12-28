<script>
  import { api } from "../api.js";
  import Icon from "../Icon.svelte";
  import { viewportHeaders } from "./calendar.js";
  let { delivery, onsettle = () => {} } = $props();
  let updated = $state(null);
  let state = $derived(updated?.original === delivery ? updated.value : delivery);

  $effect(() => {
    const original = delivery;
    if (!original?.PollURL) return;
    const controller = new AbortController();
    let timer;
    async function poll() {
      try {
        const value = await api(original.PollURL, { signal: controller.signal, headers: viewportHeaders() });
        if (controller.signal.aborted) return;
        if (value) {
          updated = { original, value };
          onsettle();
          return;
        }
      } catch {
        if (controller.signal.aborted) return;
      }
      timer = setTimeout(poll, 2000);
    }
    timer = setTimeout(poll, 2000);
    return () => { controller.abort(); clearTimeout(timer); };
  });
</script>

{#if state?.State}
  <p class="mail-invite-reply-state" data-mail-invite-reply-state={state.State} role="status">
    {#if state.State === "pending"}<span class="mail-invite-spinner" aria-hidden="true"></span>
    {:else if state.State === "sent"}<Icon name="check-circle" class="size-4 shrink-0" />
    {:else if ["failed", "uncertain"].includes(state.State)}<Icon name="exclamation-circle" class="size-4 shrink-0" />{/if}
    <span>{state.Text}{#if state.Time} <time datetime={state.DateTime}>{state.Time}</time>{/if}</span>
  </p>
{/if}
