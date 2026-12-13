function page(r) {
    setTimeout(function () { r.internalRedirect('/index.html'); }, 500);
}

export default { page };
