import { useLocation, useNavigate, useParams } from "@solidjs/router";
import { createMemo, createSignal, For, Loading, Show } from "solid-js";
import { getGroup, getHomeGroup } from "./assignment";
import { categories, categoryName, findProduct, freeShippingAt, products, type Category, type Product, yen } from "./catalog";
import { useShop } from "./shop";
import { Breadcrumbs, EmptyState, Icon, ProductCard, ProductPhoto } from "./ui";

export function HomePage() {
  const shop = useShop();
  const group = createMemo(getHomeGroup);
  const discoveryGroup = createMemo(() => getGroup("home-discovery-cues"));

  function categorySummary(categoryId: Category) {
    const items = products.filter((product) => product.category === categoryId);
    const prices = items.map((product) => product.price);
    const min = Math.min(...prices);
    const max = Math.max(...prices);
    const priceRange = min === max ? yen(min) : `${yen(min)}〜${yen(max)}`;
    const inStock = items.filter((product) => shop.inventory(product) > 0).length;
    return `${priceRange}・在庫あり ${inStock}/${items.length}点`;
  }

  return (
    <>
      <section class="hero page-shell">
        <div class="hero-content">
          <h1>毎日に、<br />手になじむ道具を。</h1>
          <p>台所、収納、文具。使うたびに愛着がわく、<br class="desktop-only" />暮らしの道具を集めました。</p>
          <Loading>
            <a class="button button-primary" href="/products">{group() === 1 ? "暮らしの道具を探す" : "商品を見る"} <Icon name="arrow" /></a>
          </Loading>
        </div>
      </section>
      <section class="page-shell home-section" aria-label="おすすめの商品">
        <div class="section-heading"><h2>おすすめの商品</h2><a href="/products">すべての商品 <Icon name="arrow" /></a></div>
        <Loading fallback={
          <div class="product-grid">
            <For each={products.slice(0, 4)}>{(product) => <ProductCard product={product} />}</For>
          </div>
        }>
          <Show when={discoveryGroup() === 1}>
            <p class="home-discovery-note">{yen(freeShippingAt)}以上のご注文で送料無料・在庫のある商品は通常2〜4日で発送</p>
          </Show>
          <div class="product-grid">
            <For each={products.slice(0, 4)}>{(product) => <ProductCard product={product} showDiscoveryMeta={discoveryGroup() === 1} />}</For>
          </div>
        </Loading>
      </section>
      <section class="page-shell home-section" aria-label="カテゴリから探す">
        <div class="section-heading"><h2>カテゴリから探す</h2></div>
        <Loading fallback={
          <div class="category-grid">
            <For each={categories}>{(category) => (
              <a class="category-card" href={`/products?category=${category.id}`}>
                <Show when={findProduct(category.productId)}>{(product) => <ProductPhoto product={product()} decorative />}</Show>
                <div><h3>{category.name}</h3><p>{category.description}</p></div><Icon name="arrow" />
              </a>
            )}</For>
          </div>
        }>
          <div class="category-grid">
            <For each={categories}>{(category) => (
              <a class="category-card" href={`/products?category=${category.id}`}>
                <Show when={findProduct(category.productId)}>{(product) => <ProductPhoto product={product()} decorative />}</Show>
                <div>
                  <h3>{category.name}</h3>
                  <p>{category.description}</p>
                  <Show when={discoveryGroup() === 1}>
                    <p class="category-meta">{categorySummary(category.id)}</p>
                  </Show>
                </div>
                <Icon name="arrow" />
              </a>
            )}</For>
          </div>
        </Loading>
      </section>
    </>
  );
}

export function CatalogPage() {
  const location = useLocation();
  const navigate = useNavigate();
  const shop = useShop();
  const params = createMemo(() => new URLSearchParams(location.search));
  const query = () => params().get("q")?.trim() ?? "";
  const category = () => params().get("category") ?? "";
  const title = () => location.pathname === "/search" ? "検索結果" : categoryName(category());
  const filtered = createMemo(() => {
    const maxPrice = Number(params().get("max"));
    const inStock = params().get("stock") === "1";
    const words = query().normalize("NFKC").toLowerCase().split(/\s+/).filter(Boolean);
    const result = products.filter((product) => {
      const text = `${product.name} ${categoryName(product.category)} ${product.keywords}`.normalize("NFKC").toLowerCase();
      return (!category() || product.category === category()) && (!inStock || shop.inventory(product) > 0) &&
        (!maxPrice || product.price <= maxPrice) && words.every((word) => text.includes(word));
    });
    const sort = params().get("sort");
    if (sort === "price-asc") result.sort((a, b) => a.price - b.price);
    if (sort === "price-desc") result.sort((a, b) => b.price - a.price);
    return result;
  });

  function changeFilter(key: string, value: string) {
    const next = new URLSearchParams(location.search);
    if (value) next.set(key, value);
    else next.delete(key);
    navigate(`${location.pathname}${next.size ? `?${next}` : ""}`, { scroll: false, replace: true });
  }

  return (
    <div class="page-shell content-page">
      <Breadcrumbs current={title()} />
      <h1>{title()}</h1>
      <Show when={query()}><p class="page-subtitle">「{query()}」に一致する商品</p></Show>
      <div class="filters">
        <label><span id="filter-category">カテゴリ</span><select aria-labelledby="filter-category" value={category()} onChange={(event) => changeFilter("category", event.currentTarget.value)}>
          <option value="">すべて</option>
          <For each={categories}>{(entry) => <option value={entry.id}>{entry.name}</option>}</For>
        </select></label>
        <label><span id="filter-price">価格</span><select aria-labelledby="filter-price" value={params().get("max") ?? ""} onChange={(event) => changeFilter("max", event.currentTarget.value)}>
          <option value="">指定なし</option><option value="1500">1,500円以下</option><option value="2000">2,000円以下</option><option value="3000">3,000円以下</option>
        </select></label>
        <label class="stock-filter"><input type="checkbox" checked={params().get("stock") === "1"} onChange={(event) => changeFilter("stock", event.currentTarget.checked ? "1" : "")} />在庫ありのみ</label>
        <label class="sort-filter"><span id="filter-sort">並び順</span><select aria-labelledby="filter-sort" value={params().get("sort") ?? ""} onChange={(event) => changeFilter("sort", event.currentTarget.value)}>
          <option value="">おすすめ順</option><option value="price-asc">価格の低い順</option><option value="price-desc">価格の高い順</option>
        </select></label>
      </div>
      <p class="results-count" aria-live="polite">{filtered().length}件の商品</p>
      <Show when={filtered().length > 0} fallback={<EmptyState title="商品が見つかりませんでした" description="別のキーワードや絞り込み条件をお試しください。" action={{ href: "/products", label: "すべての商品を見る" }} />}>
        <div class="product-grid"><For each={filtered()}>{(product) => <ProductCard product={product} />}</For></div>
      </Show>
    </div>
  );
}

export function ProductPage() {
  const params = useParams();
  return (
    <div class="page-shell content-page">
      <Show when={findProduct(params.id)} keyed fallback={<EmptyState title="商品が見つかりませんでした" action={{ href: "/products", label: "商品一覧へ" }} />}>
        {(product) => <ProductDetail product={product} />}
      </Show>
    </div>
  );
}

function ProductDetail(props: { product: Product }) {
  const shop = useShop();
  const [quantity, setQuantity] = createSignal(1);
  const [notice, setNotice] = createSignal("");
  const available = () => Math.max(0, shop.inventory(props.product) - shop.quantityOf(props.product.id));

  function addToCart() {
    const count = Math.min(quantity(), available());
    if (count <= 0) return;
    shop.setQuantity(props.product, shop.quantityOf(props.product.id) + count);
    setNotice(`${count}点をカートに入れました。`);
    setQuantity(1);
  }

  return (
    <>
      <Breadcrumbs current={props.product.name} parent={{ href: "/products", label: "商品一覧" }} />
      <div class="product-detail">
        <ProductPhoto product={props.product} />
        <div class="product-detail-copy">
          <a class="category-link" href={`/products?category=${props.product.category}`}>{categoryName(props.product.category)}</a>
          <h1>{props.product.name}</h1>
          <p class="detail-price">{yen(props.product.price)} <small>税込</small></p>
          <p class="detail-description">{props.product.description}</p>
          <p class="stock-status">{shop.inventory(props.product) ? "在庫あり・通常2〜4日で発送" : "在庫なし"}</p>
          <div class="add-to-cart">
            <label class="quantity-picker"><span id="product-quantity">数量</span><select aria-labelledby="product-quantity" value={quantity()} disabled={!available()} onChange={(event) => setQuantity(Number(event.currentTarget.value))}>
              <Show when={available() > 0} fallback={<option value="0">0</option>}>
                <For each={Array.from({ length: available() }, (_, index) => index + 1)}>{(count) => <option value={count}>{count}</option>}</For>
              </Show>
            </select></label>
            <button class="button button-primary" type="button" disabled={!available()} onClick={addToCart}><Icon name="bag" />カートに入れる</button>
          </div>
          <p class="cart-notice" role="status">{notice()} <Show when={notice() || (shop.inventory(props.product) > 0 && !available())}><a href="/cart">カートを見る</a></Show></p>
          <dl class="product-specs"><div><dt>素材</dt><dd>{props.product.material}</dd></div><div><dt>サイズ</dt><dd>{props.product.size}</dd></div></dl>
        </div>
      </div>
    </>
  );
}
