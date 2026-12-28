<script>
  import { api } from "../api.js";

  let { name, label, value = $bindable(""), placeholder = "", addresses = false } = $props();
  const id = $props.id();
  let focused = $state(false);
  let selection = $state(-1);
  let options = $state([]);
  let input = $state(null);
  let query = $derived(addresses ? value.split(",").at(-1)?.trim() ?? "" : value.trim());
  let visible = $derived(focused && options.length > 0);

  $effect(() => {
    const term = query;
    const source = value;
    const isFocused = focused;
    options = [];
    selection = -1;
    if (!isFocused || term.length < 2) return;
    const controller = new AbortController();
    const params = new URLSearchParams(addresses ? { attendees: source } : { q: term });
    const timer = setTimeout(async () => {
      try {
        const response = await api((addresses ? "/compose/suggest?" : "/calendar/timezones?") + params, { signal: controller.signal });
        if (controller.signal.aborted) return;
        options = addresses ? (response?.Suggestions ?? []).map((item) => ({
          label: item.Name && item.Name !== item.Address ? `${item.Name} · ${item.Address}` : item.Address,
          value: item.Name && !/[,<>"]/.test(item.Name) ? `${item.Name} <${item.Address}>` : item.Address,
        })) : (response ?? []).map((item) => ({ label: item.label, value: item.id }));
      } catch {
        if (!controller.signal.aborted) options = [];
      }
    }, 160);
    return () => { controller.abort(); clearTimeout(timer); };
  });

  function choose(option) {
    const previous = addresses ? value.slice(0, value.lastIndexOf(",") + 1).trimEnd() : "";
    value = addresses ? (previous ? previous + " " : "") + option.value + ", " : option.value;
    options = [];
    selection = -1;
    input?.focus();
  }

  function keys(event) {
    if (!visible) return;
    switch (event.key) {
      case "ArrowDown":
        selection = (selection + 1) % options.length;
        break;
      case "ArrowUp":
        selection = selection <= 0 ? options.length - 1 : selection - 1;
        break;
      case "Enter":
        if (selection < 0) return;
        choose(options[selection]);
        break;
      case "Escape":
        options = [];
        event.stopPropagation();
        break;
      default:
        return;
    }
    event.preventDefault();
  }
</script>

<div class="calendar-field calendar-zone-field relative">
  <label for={id}>{label}</label>
  <input id={id} class="workspace-field" type="text" {name} {placeholder} bind:value bind:this={input}
    role="combobox" aria-autocomplete="list" aria-expanded={visible} aria-controls={id + "-options"}
    aria-activedescendant={visible && selection >= 0 ? id + "-" + selection : undefined}
    autocomplete="off" autocapitalize="off" spellcheck="false"
    onfocus={() => focused = true} onblur={() => focused = false} onkeydown={keys} />
  <div id={id + "-options"} class="calendar-zone-options" role="listbox" aria-label={label + " suggestions"} hidden={!visible}>
    {#each options as option, index}
      <button id={id + "-" + index} type="button" role="option" aria-selected={selection === index} tabindex="-1"
        class="calendar-zone-option w-full text-left" onpointerdown={(event) => event.preventDefault()} onclick={() => choose(option)}>{option.label}</button>
    {/each}
  </div>
</div>
