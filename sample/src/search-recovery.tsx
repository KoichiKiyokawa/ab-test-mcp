import { useLocation } from "@solidjs/router";
import { createMemo, For, Loading, Show } from "solid-js";
import { getGroup } from "./assignment";
import { categories } from "./catalog";
import { EmptyState } from "./ui";

function DefaultResults() {
  return <EmptyState title="商品が見つかりませんでした" description="別のキーワードや絞り込み条件をお試しください。" action={{ href: "/products", label: "すべての商品を見る" }} />;
}

export function EmptyResults(props: { query: string; matchCount: number }) {
  const location = useLocation();
  const group = createMemo(() => location.pathname === "/search" && props.query ? getGroup("search-recovery") : 0);
  const relaxedURL = () => {
    const next = new URLSearchParams(location.search);
    for (const key of ["category", "max", "stock"]) next.delete(key);
    return `/search?${next}`;
  };

  return (
    <Loading fallback={<DefaultResults />}>
      <Show when={group() === 1} fallback={<DefaultResults />}>
        <section class="empty-state">
          <h2>商品が見つかりませんでした</h2>
          <Show when={props.matchCount > 0} fallback={<a class="button button-primary" href="/products">すべての商品を見る</a>}>
            <p>キーワードを残して、絞り込み条件を解除できます。</p>
            <a class="button button-primary" href={relaxedURL()}>絞り込みを解除して{props.matchCount}件を見る</a>
          </Show>
          <nav aria-label="カテゴリから探し直す" class="action-row justify-center">
            <For each={categories}>{(entry) => (
              <a class="text-link px-2 py-3" href={`/products?category=${entry.id}`}>{entry.name}</a>
            )}</For>
          </nav>
        </section>
      </Show>
    </Loading>
  );
}
