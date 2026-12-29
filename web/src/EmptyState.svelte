<script>
  import Icon from './Icon.svelte'

  let { icon, title, description, compact = false, children } = $props()
</script>

<div class={['empty-state', { compact }]}>
  {#if icon}
    <div class="empty-illustration" aria-hidden="true">
      <span class="empty-icon"><Icon name={icon} class="size-full" /></span>
    </div>
  {/if}
  <div class="empty-copy">
    <p class="empty-title">{title}</p>
    {#if description}<p class="empty-description">{description}</p>{/if}
  </div>
  {#if children}<div class="empty-actions">{@render children()}</div>{/if}
</div>

<style>
  .empty-state {
    display: grid;
    place-content: center;
    justify-items: center;
    gap: .875rem;
    inline-size: 100%;
    min-inline-size: 0;
    max-inline-size: 32rem;
    min-block-size: clamp(11rem, 30dvh, 20rem);
    margin: auto;
    padding: clamp(1.25rem, 4vw, 2.75rem) 1rem;
    text-align: center;
    overflow-wrap: anywhere;
  }

  .compact {
    gap: .5rem;
    min-block-size: 0;
    margin-block: 0;
    padding: .875rem .5rem 1rem;
  }

  .empty-illustration {
    --tile-size: 3.75rem;
    position: relative;
    isolation: isolate;
    display: grid;
    place-items: center;
    inline-size: calc(var(--tile-size) + 1.75rem);
    block-size: calc(var(--tile-size) + 1rem);
  }

  .empty-illustration::before {
    content: '';
    position: absolute;
    inset: 0;
    z-index: -2;
    background: radial-gradient(circle, color-mix(in srgb, var(--color-indigo-500) 35%, transparent) 1px, transparent 1.5px) center / 8px 8px;
    mask-image: radial-gradient(ellipse, black 30%, transparent 76%);
  }

  .empty-icon {
    position: relative;
    display: grid;
    place-items: center;
    inline-size: var(--tile-size);
    aspect-ratio: 1;
    padding: 1rem;
    border: 1px solid color-mix(in srgb, var(--color-indigo-500) 27%, var(--color-zinc-800));
    border-radius: 30%;
    color: var(--color-indigo-300);
    background: linear-gradient(155deg,
      color-mix(in srgb, var(--color-indigo-500) 18%, var(--color-zinc-900)),
      color-mix(in srgb, var(--color-indigo-500) 5%, var(--color-zinc-900)));
  }

  .empty-icon::before {
    content: '';
    position: absolute;
    z-index: -1;
    inset: 1px;
    border: inherit;
    border-radius: inherit;
    transform: translate(.3rem, -.14rem) rotate(12deg);
  }

  .compact .empty-illustration { --tile-size: 2.5rem; }
  .compact .empty-icon { padding: .625rem; }

  .empty-copy { min-inline-size: 0; }

  .empty-title {
    color: var(--color-zinc-100);
    font-size: var(--text-lg);
    font-weight: 650;
    line-height: 1.3;
    letter-spacing: -.025em;
  }

  .compact .empty-title { font-size: calc(.9375rem * var(--app-font-scale)); }

  .empty-description {
    max-inline-size: 34ch;
    text-wrap: balance;
    margin: .375rem auto 0;
    color: var(--color-zinc-400);
    font-size: var(--text-sm);
    line-height: 1.55;
  }

  .compact .empty-description { font-size: calc(.8125rem * var(--app-font-scale)); }

  .empty-actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: .5rem;
  }
</style>
