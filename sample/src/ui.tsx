import { useLocation, useNavigate } from "@solidjs/router";
import type { JSX } from "@solidjs/web";
import { For, Show } from "solid-js";
import { categories, freeShippingAt, type Product, yen } from "./catalog";
import { useShop } from "./shop";

const iconPaths = {
  search: ["m21 21-4.3-4.3", "M19 11a8 8 0 1 1-16 0 8 8 0 0 1 16 0Z"],
  bag: ["M6 7h12l2 14H4L6 7Z", "M9 9V6a3 3 0 0 1 6 0v3"],
  user: ["M4 21v-2a4 4 0 0 1 4-4h8a4 4 0 0 1 4 4v2", "M16 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z"],
  arrow: ["M4 12h15", "m13 6 6 6-6 6"],
  check: ["m4 12 5 5L20 6"],
  leaf: ["M20 4C9 4 4 8 4 15a5 5 0 0 0 5 5c7 0 11-5 11-16Z", "M4 20 14 10"],
} as const;

export function Icon(props: { name: keyof typeof iconPaths }) {
  return (
    <svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
      <For each={iconPaths[props.name]}>{(path) => <path d={path} />}</For>
    </svg>
  );
}

export function Storefront(props: { children: JSX.Element }) {
  const shop = useShop();
  const navigate = useNavigate();
  const location = useLocation();

  function search(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    const raw = new FormData(event.currentTarget).get("q");
    const query = typeof raw === "string" ? raw.trim() : "";
    navigate(query ? `/search?${new URLSearchParams({ q: query })}` : "/products");
  }

  return (
    <>
      <a class="skip-link" href="#content">本文に進む</a>
      <p class="notice-bar">{yen(freeShippingAt)}以上のお買い上げで送料無料</p>
      <header class="store-header">
        <div class="page-shell header-main">
          <a class="wordmark" href="/" aria-label="日々の道具 トップ"><Icon name="leaf" /> 日々の道具</a>
          <form role="search" class="site-search" onSubmit={search}>
            <input aria-label="商品を検索" name="q" placeholder="商品名やカテゴリで検索" value={new URLSearchParams(location.search).get("q") ?? ""} />
            <button type="submit" aria-label="検索"><Icon name="search" /></button>
          </form>
          <nav aria-label="アカウントとカート" class="header-actions">
            <a href={shop.activeMember() ? "/account/orders" : "/login"} aria-label={shop.activeMember() ? "注文履歴" : "ログイン"}>
              <Icon name="user" /><span class="header-label">{shop.activeMember() ? "注文履歴" : "ログイン"}</span>
            </a>
            <a href="/cart" aria-label={`カート ${shop.cartCount()}点`}>
              <Icon name="bag" /><span class="header-label">カート</span><span class="cart-count" aria-hidden="true">{shop.cartCount()}</span>
            </a>
          </nav>
        </div>
        <nav aria-label="商品カテゴリ" class="page-shell catalog-nav">
          <a href="/products">すべての商品</a>
          <For each={categories}>{(category) => <a href={`/products?category=${category.id}`}>{category.name}</a>}</For>
        </nav>
      </header>
      <main id="content" tabindex="-1">{props.children}</main>
      <footer class="store-footer">
        <div class="page-shell footer-inner">
          <a class="wordmark" href="/"><Icon name="leaf" /> 日々の道具</a>
          <nav aria-label="フッター">
            <a href="/products">商品一覧</a>
            <a href="/account/orders">注文履歴</a>
          </nav>
          <small>架空のECサイト・デモ注文用</small>
        </div>
      </footer>
    </>
  );
}

export function ProductPhoto(props: { product: Product; decorative?: boolean }) {
  return <div class="product-photo" style={{ "background-position": props.product.position }}
    role={props.decorative ? undefined : "img"} aria-label={props.decorative ? undefined : props.product.name} />;
}

export function ProductCard(props: { product: Product; showDiscoveryMeta?: boolean }) {
  const shop = useShop();
  const stock = () => shop.inventory(props.product);
  const remainingForFreeShipping = () => Math.max(0, freeShippingAt - props.product.price);
  const stockLabel = () => {
    const count = stock();
    if (count <= 0) return "在庫なし";
    if (count <= 5) return `残り${count}点`;
    return "在庫あり";
  };
  return (
    <article class="product-card">
      <a href={`/products/${props.product.id}`}>
        <ProductPhoto product={props.product} decorative />
        <h3>{props.product.name}</h3>
        <p>
          {yen(props.product.price)}{" "}
          <Show when={!stock() && !props.showDiscoveryMeta}><span class="out-of-stock">在庫なし</span></Show>
        </p>
        <Show when={props.showDiscoveryMeta}>
          <div class="product-discovery-meta">
            <span class={stock() <= 5 ? "stock-badge stock-badge-low" : "stock-badge"}>{stockLabel()}</span>
            <span class="shipping-cue">
              {remainingForFreeShipping() === 0 ? "送料無料対象" : `あと${yen(remainingForFreeShipping())}で送料無料`}
            </span>
          </div>
        </Show>
      </a>
    </article>
  );
}

export function Breadcrumbs(props: { current: string; parent?: { href: string; label: string } }) {
  return (
    <nav aria-label="パンくずリスト" class="breadcrumbs">
      <a href="/">トップ</a>
      <Show when={props.parent}>{(parent) => <><span aria-hidden="true">/</span><a href={parent().href}>{parent().label}</a></>}</Show>
      <span aria-hidden="true">/</span><span aria-current="page">{props.current}</span>
    </nav>
  );
}

export function EmptyState(props: { title: string; description?: string; action?: { href: string; label: string } }) {
  return (
    <section class="empty-state">
      <h2>{props.title}</h2>
      <Show when={props.description}><p>{props.description}</p></Show>
      <Show when={props.action}>{(action) => <a class="button button-primary" href={action().href}>{action().label}</a>}</Show>
    </section>
  );
}

export function Field(props: JSX.IntrinsicElements["input"] & { label: string }) {
  return <label class="form-field"><span>{props.label}</span><input name={props.name} type={props.type} autocomplete={props.autocomplete}
    value={props.value} required={props.required} placeholder={props.placeholder} inputmode={props.inputmode} pattern={props.pattern} /></label>;
}
