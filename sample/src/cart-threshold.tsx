import { createMemo, Loading, Show } from "solid-js";
import { getGroup } from "./assignment";
import { freeShippingAt, products, yen } from "./catalog";
import { useShop } from "./shop";
import { ProductPhoto } from "./ui";

const byPrice = [...products].sort((a, b) => a.price - b.price);

export function FreeShippingSuggestion() {
  const shop = useShop();
  const group = createMemo(() => getGroup("cart-threshold"));
  const suggestion = () => byPrice.find((product) =>
    product.price >= freeShippingAt - shop.subtotal() &&
    !shop.quantityOf(product.id) && shop.inventory(product) > 0);

  return (
    <Loading>
      <Show when={group() === 1 && suggestion()} keyed>
        {(product) => (
          <a class="shipping-suggestion" href={`/products/${product.id}`}>
            <ProductPhoto product={product} decorative />
            <div>
              <strong>{product.name}</strong>
              <p>{yen(product.price)} <span class="text-link">詳細を見る</span></p>
            </div>
            <p>1点追加した場合の合計 <strong>{yen(shop.subtotal() + product.price)}</strong>（送料無料）</p>
          </a>
        )}
      </Show>
    </Loading>
  );
}
