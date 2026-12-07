/*
Assignment: Language Study Project - Part 3; Authors: Aryaman Mehra & Mayur Valecha; Course: CSc 372; Instructor: L. McCann; TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa; Due Date: 12/07/2026.
Description: Loads the actual synthetic catalog and submits same-origin checkout requests. The UI never fakes checkout outcomes and displays the backend version returned by the server.
Language: JavaScript (vanilla, browser). External packages: none. Execution: embedded at /app.js. Input: GET /products and POST /checkout. Deficiencies: no cart persistence, payments or real fulfillment; intentionally a demo fixture.
*/
"use strict";

/*
Function: fetchProducts
Purpose: Loads catalog entries from the real demo backend and constructs product cards.
Precondition: The current backend exposes GET /products.
Postcondition: Product grid contains safely rendered live catalog values or an error message.
Parameters: None.
Returns: Promise resolving when the catalog has been rendered.
*/
async function fetchProducts() {
  const grid = document.getElementById("products"); // Product catalog container.
  try {
    const response = await fetch("/products", { cache: "no-store" }); // Same-origin real catalog request.
    const products = await response.json(); // Actual server-provided catalog.
    if (!response.ok || !Array.isArray(products)) throw new Error(products.error || "Catalog unavailable");
    grid.replaceChildren();
    for (const [index, product] of products.entries()) { // Product catalog order matches the server.
      const card = document.createElement("article"); // One safely constructed catalog card.
      const art = document.createElement("div"); // Decorative synthetic product illustration.
      const info = document.createElement("div"); // Product title and price row.
      const details = document.createElement("div"); // Name and explanatory label.
      const name = document.createElement("h3"); // Catalog product name.
      const note = document.createElement("p"); // Synthetic product descriptor.
      const price = document.createElement("span"); // Catalog price.
      const button = document.createElement("button"); // Checkout action.
      const shape = document.createElement("div"); // CSS illustration shape.
      card.className = "product-card";
      art.className = `product-art ${index === 0 ? "mug-art" : "shirt-art"}`;
      shape.className = `product-shape ${index === 0 ? "mug-shape" : "shirt-shape"}`;
      if (index === 0) {
        const stamp = document.createElement("span"); // ARES brand mark on the mug drawing.
        stamp.className = "mug-stamp";
        stamp.textContent = "A";
        shape.append(stamp);
      }
      art.append(shape);
      info.className = "product-info";
      name.textContent = product.name;
      note.textContent = "Synthetic catalog item · Simulated checkout";
      details.append(name, note);
      price.className = "price";
      price.textContent = `$${Number(product.price).toFixed(2)}`;
      info.append(details, price);
      button.className = "checkout-button";
      button.type = "button";
      button.textContent = "SIMULATE CHECKOUT";
      // Click callback submits this catalog product using its server-provided identity.
      button.addEventListener("click", () => checkout(product.id, product.name));
      card.append(art, info, button);
      grid.append(card);
    }
  } catch (failure) { // failure is the actual fetch, JSON or rendering error shown safely to the user.
    const message = document.createElement("p"); // Safe catalog failure message.
    message.className = "loading-card";
    message.textContent = failure.message;
    grid.replaceChildren(message);
  }
}

/*
Function: checkout
Purpose: Posts the required one-field product payload and shows the actual server response.
Precondition: productID is a catalog product and the demo backend is reachable.
Postcondition: Dialog shows backend version/total/free-shipping or actual HTTP error.
Parameters: productID (in) - selected catalog identifier.
  productName (in) - selected product display name.
Returns: Promise resolving after the checkout response is displayed.
*/
async function checkout(productID, productName) {
  const dialog = document.getElementById("checkout-dialog"); // Checkout result dialog.
  const output = document.getElementById("checkout-result"); // Safe result text container.
  const buttons = document.querySelectorAll(".checkout-button"); // Prevent duplicate checkout submissions.
  for (const button of buttons) button.disabled = true; // button is one action whose enabled state follows the current request lifecycle.
  output.className = "result-box";
  output.textContent = `Sending a real checkout request for ${productName}…`;
  dialog.showModal();
  try {
    const response = await fetch("/checkout", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ product_id: productID }) }); // Actual same-origin backend request.
    const payload = await response.json(); // Exact success or error response from this backend.
    if (!response.ok) throw new Error(payload.error || `Checkout failed (${response.status})`);
    output.classList.add("success");
    output.textContent = `Handled by backend ${payload.version}. Simulated total: $${Number(payload.total).toFixed(2)}.${payload.free_shipping ? " Version v2 includes the free-shipping demo feature." : ""}`;
  } catch (failure) { // failure is the actual fetch, JSON or rendering error shown safely to the user.
    output.classList.add("failure");
    output.textContent = `The backend returned a checkout failure: ${failure.message}`;
  } finally {
    for (const button of buttons) button.disabled = false; // button is one action whose enabled state follows the current request lifecycle.
  }
}

/*
Function: closeCheckoutDialog
Purpose: Closes the result dialog and returns focus to the product collection.
Precondition: Dialog exists.
Postcondition: Dialog is closed and focus moves to the collection heading when available.
Parameters: None.
Returns: None.
*/
function closeCheckoutDialog() {
  document.getElementById("checkout-dialog").close();
  document.getElementById("collection").scrollIntoView({ block: "nearest" });
}

document.getElementById("close-dialog").addEventListener("click", closeCheckoutDialog);
document.getElementById("done-button").addEventListener("click", closeCheckoutDialog);
fetchProducts();
