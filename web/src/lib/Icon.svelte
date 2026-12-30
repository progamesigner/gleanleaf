<script lang="ts">
  interface Props {
    name: string;
  }

  let { name }: Props = $props();
const icons:Record<string,string> = {
  star:"M6 3h12v18l-6-4-6 4Z", ask:"M12 2Q11 11 3 12Q11 13 12 22Q13 13 21 12Q13 11 12 2Z",
  plus:'M5 12h14M12 5v14', close:'M5 5l14 14M5 19 19 5', menu:'M3 5h18M3 12h18M3 19h18',
  up:'m6 15 6-6 6 6', down:'m6 9 6 6 6-6', left:'m15 6-6 6 6 6',
  settings:'M3 7h4m4 0h10M3 17h10m4 0h4M7 4h4v6H7zM13 14h4v6h-4z',
  keys:'M2 5h20v14H2zM6 9h.1M10 9h.1M14 9h.1M18 9h.1M8 14h8',
  refresh:'M20 10a8 8 0 1 0-1 7M20 4v6h-6',
  type:'M3 18 9 4l6 14M6 12h6M16 11h4v7h-4v-4h4',
  trash:'M3 6h18M9 3h6M6 6l1 15h10l1-15M10 10v7M14 10v7',
  read:'m4 12 5 5L20 6', unread:'M20 12a8 8 0 1 1-8-8M21 6a3 3 0 1 1-6 0 3 3 0 0 1 6 0',
  folder:'M2 5h8l2 3h10v12H2z', rss:'M4 4a16 16 0 0 1 16 16M4 10a10 10 0 0 1 10 10M6 19a1 1 0 1 1-2 0 1 1 0 1 1 2 0',
  newsletter:'M2 5h20v14H2zM2 6l10 8L22 6',
  web:'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M3 12h18M12 3q-8 9 0 18 8-9 0-18',
  book:'M12 6Q8 3 2 4v15q6-1 10 2 4-3 10-2V4Q16 3 12 6v15',
  open:'M10 5H4v15h15v-6M14 4h6v6M20 4 10 14'
};
</script>
<svg viewBox="0 0 24 24" aria-hidden="true"><path d={icons[name]}/></svg>
