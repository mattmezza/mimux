<script>
  let { name = '', url, class: classes = 'size-9 text-sm' } = $props()
  let initials = $derived(name.trim().split(/\s+/).slice(0, 2).map((part) => [...part][0] || '').join('').toLocaleUpperCase() || '?')
</script>

<span class={'relative inline-grid shrink-0 place-items-center overflow-hidden rounded-full bg-indigo-500/15 text-indigo-300 ' + classes} aria-hidden="true">
  <span>{initials}</span>
  {#if url}
    <img class="absolute inset-0 size-full object-cover" src={url} alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer"
      onerror={(e) => e.currentTarget.hidden = true} />
  {/if}
</span>
