import { createRouter } from "@solidjs/router";
import { render } from "@solidjs/web";
import { CatalogPage, HomePage, ProductPage } from "./catalog-pages";
import { AccountPage, CartPage, CheckoutPage, CompletePage, LoginPage, SignupPage } from "./purchase-pages";
import { createShop, ShopContext } from "./shop";
import { EmptyState, Storefront } from "./ui";
import "./styles.css";

const Router = createRouter({
  routes: [
    { path: "/", component: HomePage },
    { path: "/products", component: CatalogPage },
    { path: "/search", component: CatalogPage },
    { path: "/products/:id", component: ProductPage },
    { path: "/cart", component: CartPage },
    { path: "/checkout", component: CheckoutPage },
    { path: "/checkout/complete", component: CompletePage },
    { path: "/login", component: LoginPage },
    { path: "/signup", component: SignupPage },
    { path: "/account/orders", component: AccountPage },
    { path: "*404", component: () => <div class="page-shell content-page"><EmptyState title="ページが見つかりませんでした" action={{ href: "/", label: "トップへ" }} /></div> },
  ],
});

const root = document.getElementById("app");
if (!root) throw new Error("App mount element is missing");

render(() => (
  <ShopContext value={createShop()}>
    <Router>{(props) => <Storefront>{props.children}</Storefront>}</Router>
  </ShopContext>
), root);
