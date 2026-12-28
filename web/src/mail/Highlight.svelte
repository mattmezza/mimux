<script>
  import {highlight} from './state.js'
  let {text = '', terms = []} = $props()
</script>
{#each highlight(text, terms) as part}{#if part.match}<mark class="rounded-sm bg-amber-300/30 text-inherit">{part.text}</mark>{:else}{part.text}{/if}{/each}
