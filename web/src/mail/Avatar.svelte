<script>
  let {message, prefs = {}, reader = false} = $props()
  let failed = $state(false)
</script>
<span aria-hidden="true" class="relative grid shrink-0 place-items-center overflow-hidden text-xs font-semibold text-white select-none {reader ? 'size-9' : 'size-8'} {prefs.AvatarShape === 'square' ? 'rounded-none' : prefs.AvatarShape === 'rounded' ? 'rounded-md' : 'rounded-full'}" style:background-color={message.AvatarColor}>
  {message.Initials}
  {#if !reader && prefs.ShowFavicon && message.Favicon && !failed}
    <img class="absolute inset-0 size-full bg-white object-cover" src={message.Favicon} alt="" loading="lazy" onerror={() => failed = true}>
  {/if}
</span>
