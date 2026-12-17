// A decision that fails without a proper refusal leaves the page as it is, so say that it
// failed. A failed poll needs no message: the next one is two seconds away.
for (const failure of ["htmx:responseError", "htmx:sendError"]) {
  document.addEventListener(failure, (event) => {
    const message = document.getElementById("decision-unanswered");
    if (event.detail.requestConfig.verb === "post" && message) message.hidden = false;
  });
}
