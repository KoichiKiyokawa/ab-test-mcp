import { useLocation, useNavigate } from "@solidjs/router";
import { createMemo, createSignal, For, Loading, Show } from "solid-js";
import { getGroup } from "./assignment";
import { categories, categoryName, freeShippingAt, products, shippingFee, type Product, yen } from "./catalog";
import { demoMember, paymentMethods, type Order, useShop } from "./shop";
import { Breadcrumbs, EmptyState, Field, Icon, ProductPhoto } from "./ui";

function Totals(props: { subtotal: number; shipping: number }) {
  return (
    <dl class="totals">
      <div><dt>商品小計</dt><dd>{yen(props.subtotal)}</dd></div>
      <div><dt>送料</dt><dd>{props.shipping ? yen(props.shipping) : "無料"}</dd></div>
      <div class="total-line"><dt>お支払い合計 <small>税込</small></dt><dd>{yen(props.subtotal + props.shipping)}</dd></div>
    </dl>
  );
}

export function CartPage() {
  const shop = useShop();
  return (
    <div class="page-shell content-page">
      <Breadcrumbs current="カート" /><h1>カート</h1>
      <Show when={shop.cartCount() > 0} fallback={<EmptyState title="カートに商品が入っていません" action={{ href: "/products", label: "商品を見る" }} />}>
        <div class="purchase-layout">
          <section aria-label="カート内の商品" class="cart-list">
            <For each={shop.cart()}>{({ product, quantity }) => (
              <article class="cart-row">
                <a class="cart-photo" href={`/products/${product.id}`} tabindex="-1" aria-hidden="true"><ProductPhoto product={product} decorative /></a>
                <div class="cart-item-info">
                  <a href={`/products/${product.id}`}>{product.name}</a>
                  <p>{yen(product.price)}</p>
                  <div class="cart-item-actions">
                    <div class="stepper" aria-label={`${product.name}の数量`}>
                      <button type="button" aria-label={`${product.name}の数量を減らす`} disabled={quantity <= 1} onClick={() => shop.setQuantity(product, quantity - 1)}>−</button>
                      <span aria-label="現在の数量">{quantity}</span>
                      <button type="button" aria-label={`${product.name}の数量を増やす`} disabled={quantity >= shop.inventory(product)} onClick={() => shop.setQuantity(product, quantity + 1)}>＋</button>
                    </div>
                    <button class="text-button" type="button" aria-label={`${product.name}を削除`} onClick={() => shop.setQuantity(product, 0)}>削除</button>
                  </div>
                </div>
                <strong class="cart-line-total">{yen(product.price * quantity)}</strong>
              </article>
            )}</For>
            <a class="text-link" href="/products">買い物を続ける</a>
          </section>
          <aside class="order-summary" aria-label="注文の概要">
            <h2>注文の概要</h2><Totals subtotal={shop.subtotal()} shipping={shippingFee(shop.subtotal())} />
            <Show when={shop.subtotal() < freeShippingAt}>
              <p class="shipping-note">あと {yen(freeShippingAt - shop.subtotal())} で送料無料</p>
            </Show>
            <a class="button button-primary w-full" href="/checkout">購入手続きへ <Icon name="arrow" /></a>
          </aside>
        </div>
      </Show>
    </div>
  );
}

const demoDelivery = { recipient: "山田 花子", postal: "100-0000", address: "東京都千代田区丸の内 0-0-0（デモ）" };

export function CheckoutPage() {
  const shop = useShop();
  const navigate = useNavigate();
  const [savedAddress, setSavedAddress] = createSignal(shop.activeMember()?.id === demoMember.id);
  const [error, setError] = createSignal("");

  function submit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    const payment = paymentMethods.find((option) => option === values.get("payment"));
    if (!payment) return;
    const id = shop.placeOrder(payment);
    if (!id) {
      setError("カートの商品と在庫を確認してください。");
      return;
    }
    navigate(`/checkout/complete?${new URLSearchParams({ order: id })}`, { replace: true });
  }

  return (
    <div class="page-shell content-page">
      <Breadcrumbs current="購入手続き" parent={{ href: "/cart", label: "カート" }} /><h1>購入手続き</h1>
      <Show when={shop.cartCount() > 0} fallback={<EmptyState title="カートに商品が入っていません" action={{ href: "/products", label: "商品を見る" }} />}>
        <div class="purchase-layout">
          <form class="checkout-form" onSubmit={submit}>
            <section class="form-section">
              <h2>連絡先と配送先</h2>
              <Show when={shop.activeMember()} fallback={<p>会員の方は <a class="text-link" href="/login?next=checkout">ログイン</a> できます。</p>}>
                {(member) => <p>{member().name} 様として注文します。</p>}
              </Show>
              <Field label="メールアドレス" name="email" type="email" autocomplete="email" value={shop.activeMember()?.email} required />
              <Show when={shop.activeMember()?.id === demoMember.id}>
                <label class="saved-address"><input type="checkbox" checked={savedAddress()} onChange={(event) => setSavedAddress(event.currentTarget.checked)} />登録済みの配送先を使う</label>
              </Show>
              <Show when={savedAddress() && shop.activeMember()?.id === demoMember.id} fallback={
                <>
                  <Field label="お名前" name="recipient" autocomplete="name" required />
                  <Field label="郵便番号" name="postal" autocomplete="postal-code" placeholder="100-0000" inputmode="numeric" pattern="[0-9]{3}-?[0-9]{4}" required />
                  <Field label="住所" name="address" autocomplete="street-address" required />
                </>
              }>
                <p class="address-block">{demoDelivery.recipient}<br />〒{demoDelivery.postal}<br />{demoDelivery.address}</p>
              </Show>
            </section>
            <section class="form-section">
              <h2>支払い方法</h2>
              <label class="form-field"><span id="checkout-payment">支払い方法を選択</span><select aria-labelledby="checkout-payment" name="payment" required>
                <For each={paymentMethods}>{(method) => <option value={method}>{method}</option>}</For>
              </select></label>
              <p class="page-subtitle">デモのため、請求や配送は行われません。架空の情報をご入力ください。</p>
            </section>
            <Show when={error()}><p class="form-error" role="alert">{error()}</p></Show>
            <button class="button button-primary" type="submit">注文を確定する <Icon name="arrow" /></button>
          </form>
          <aside class="order-summary" aria-label="注文の概要">
            <h2>ご注文内容</h2>
            <ul class="order-lines"><For each={shop.cart()}>{({ product, quantity }) => <li><span>{product.name} × {quantity}</span><span>{yen(product.price * quantity)}</span></li>}</For></ul>
            <Totals subtotal={shop.subtotal()} shipping={shippingFee(shop.subtotal())} />
            <a class="text-link" href="/cart">カートに戻る</a>
          </aside>
        </div>
      </Show>
    </div>
  );
}

const dateFormat = new Intl.DateTimeFormat("ja-JP", { dateStyle: "medium", timeZone: "Asia/Tokyo" });
const orderNumber = (id: string) => `HD-${id.slice(0, 8).toUpperCase()}`;

function Receipt(props: { order: Order }) {
  return (
    <>
      <dl class="receipt-meta">
        <div><dt>注文番号</dt><dd>{orderNumber(props.order.id)}</dd></div>
        <div><dt>注文日</dt><dd>{dateFormat.format(new Date(props.order.date))}</dd></div>
        <div><dt>お支払い</dt><dd>{props.order.payment}</dd></div>
        <div><dt>配送予定</dt><dd>ご注文から2〜4日（デモ）</dd></div>
      </dl>
      <ul class="order-lines"><For each={props.order.lines}>{(line) => <li><span>{line.name} × {line.quantity}</span><span>{yen(line.price * line.quantity)}</span></li>}</For></ul>
      <Totals subtotal={props.order.subtotal} shipping={props.order.shipping} />
    </>
  );
}

const completePlacement = "complete-next-picks";

function pickNextProducts(order: Order, inventory: (product: Product) => number): Product[] {
  const orderedIds = new Set(order.lines.map((line) => line.id));
  const orderedCategories = new Set(
    products.filter((product) => orderedIds.has(product.id)).map((product) => product.category),
  );
  const available = products.filter((product) => !orderedIds.has(product.id) && inventory(product) > 0);
  const picks: Product[] = [];
  const sameCategory = available.find((product) => orderedCategories.has(product.category));
  if (sameCategory) picks.push(sameCategory);
  for (const category of categories) {
    if (picks.length >= 3) break;
    if (orderedCategories.has(category.id)) continue;
    const match = available.find((product) => product.category === category.id && !picks.includes(product));
    if (match) picks.push(match);
  }
  for (const product of available) {
    if (picks.length >= 3) break;
    if (!picks.includes(product)) picks.push(product);
  }
  return picks;
}

function CompleteNextPicks(props: { order: Order }) {
  const shop = useShop();
  const group = createMemo(() => getGroup(completePlacement));
  const picks = createMemo(() => pickNextProducts(props.order, shop.inventory));
  const orderedCategories = createMemo(() => {
    const orderedIds = new Set(props.order.lines.map((line) => line.id));
    return new Set(products.filter((product) => orderedIds.has(product.id)).map((product) => product.category));
  });

  return (
    <Loading>
      <Show when={group() === 1}>
        <section class="next-picks" aria-labelledby="complete-next-picks-heading">
          <div class="next-picks-header">
            <h2 id="complete-next-picks-heading">次のお買い物に</h2>
            <p>今回ご注文いただいた道具とあわせて検討しやすい商品とカテゴリです。</p>
          </div>
          <Show when={picks().length > 0}>
            <div class="next-picks-grid">
              <For each={picks()}>{(product) => (
                <article class="product-card next-pick-card">
                  <a href={`/products/${product.id}`}>
                    <ProductPhoto product={product} decorative />
                    <span class="next-pick-category">{categoryName(product.category)}</span>
                    <h3>{product.name}</h3>
                    <p>{yen(product.price)}</p>
                  </a>
                </article>
              )}</For>
            </div>
          </Show>
          <div class="next-picks-categories">
            <h3>カテゴリから次を探す</h3>
            <div class="next-category-links">
              <For each={categories}>{(category) => (
                <a class="next-category-link" href={`/products?category=${category.id}`}>
                  <div>
                    <strong>{category.name}</strong>
                    <span>{orderedCategories().has(category.id) ? "買い足しに" : category.description}</span>
                  </div>
                  <Icon name="arrow" />
                </a>
              )}</For>
            </div>
          </div>
          <Show when={!shop.activeMember()}>
            <p class="next-picks-member-note">
              <a class="text-link" href="/signup">会員登録</a>すると、注文履歴から過去の購入内容とあわせて次の買い物を見つけやすくなります。
            </p>
          </Show>
        </section>
      </Show>
    </Loading>
  );
}

export function CompletePage() {
  const shop = useShop();
  const location = useLocation();
  return (
    <div class="page-shell content-page narrow-page">
      <Breadcrumbs current="注文完了" />
      <Show when={shop.orderById(new URLSearchParams(location.search).get("order"))} fallback={<EmptyState title="注文が見つかりませんでした" action={{ href: "/products", label: "商品一覧へ" }} />}>
        {(entry) => (
          <>
            <div class="completion-heading"><span class="completion-icon"><Icon name="check" /></span><h1>ご注文を受け付けました</h1><p>デモ注文の内容を確認できます。</p></div>
            <section class="order-summary"><h2>注文内容</h2><Receipt order={entry()} /></section>
            <div class="action-row"><a class="button button-primary" href="/products">買い物を続ける</a>
              <Show when={shop.activeMember()}><a class="button button-secondary" href="/account/orders">注文履歴を見る</a></Show></div>
            <CompleteNextPicks order={entry()} />
          </>
        )}
      </Show>
    </div>
  );
}

export function AccountPage() {
  const shop = useShop();
  const navigate = useNavigate();
  return (
    <div class="page-shell content-page narrow-page">
      <Breadcrumbs current="注文履歴" /><h1>注文履歴</h1>
      <Show when={shop.activeMember()} fallback={<EmptyState title="ログインしてください" description="会員として注文したデモの履歴を確認できます。" action={{ href: "/login", label: "ログインへ" }} />}>
        {(member) => (
          <>
            <div class="account-heading"><p>{member().name} 様</p><button class="text-button" type="button" onClick={() => { shop.signOut(); navigate("/login"); }}>ログアウト</button></div>
            <div class="orders-list"><For each={shop.accountOrders()} fallback={<EmptyState title="注文履歴はまだありません" action={{ href: "/products", label: "商品を見る" }} />}>
              {(entry) => <section class="order-summary"><h2>{orderNumber(entry.id)}</h2><Receipt order={entry} /></section>}
            </For></div>
          </>
        )}
      </Show>
    </div>
  );
}

export function LoginPage() { return <AuthPage mode="login" />; }
export function SignupPage() { return <AuthPage mode="signup" />; }

function AuthPage(props: { mode: "login" | "signup" }) {
  const shop = useShop();
  const navigate = useNavigate();
  const location = useLocation();
  const [error, setError] = createSignal("");
  const signup = () => props.mode === "signup";
  const title = () => signup() ? "会員登録" : "ログイン";
  const next = () => new URLSearchParams(location.search).get("next") === "checkout";

  function signInWithDemo() {
    if (shop.signIn(demoMember.email)) navigate(next() ? "/checkout" : "/account/orders", { replace: true });
  }

  function submit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    const email = values.get("email");
    if (typeof email !== "string") return;
    const name = values.get("name");
    const success = signup() ? typeof name === "string" && shop.register(name, email) : shop.signIn(email);
    if (!success) {
      setError(signup() ? "お名前と、未登録のメールアドレスを入力してください。" : "そのメールアドレスの会員が見つかりませんでした。");
      return;
    }
    navigate(next() ? "/checkout" : "/account/orders", { replace: true });
  }

  return (
    <div class="page-shell content-page auth-page">
      <Breadcrumbs current={title()} /><h1>{title()}</h1>
      <form class="auth-form" onSubmit={submit}>
        <p>このブラウザ内だけで使えるデモアカウントです。架空の情報をご入力ください。</p>
        <Show when={signup()}><Field label="お名前" name="name" autocomplete="name" required /></Show>
        <Field label="メールアドレス" name="email" type="email" autocomplete="email" required />
        <Show when={error()}><p class="form-error" role="alert">{error()}</p></Show>
        <button class="button button-primary w-full" type="submit">{signup() ? "会員登録する" : "ログインする"}</button>
        <Show when={!signup()}><button class="button button-secondary w-full" type="button" onClick={signInWithDemo}>デモ会員でログイン</button></Show>
      </form>
      <p class="auth-alternative"><a class="text-link" href={`${signup() ? "/login" : "/signup"}${next() ? "?next=checkout" : ""}`}>
        {signup() ? "すでに会員の方はログイン" : "新規会員登録"}
      </a></p>
    </div>
  );
}
