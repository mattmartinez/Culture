export const $ = (id) => document.getElementById(id);

export function el(tag, className = "", ...children) {
	const node = document.createElement(tag);
	if (className) node.className = className;
	node.append(...children.filter((child) => child != null && child !== ""));
	return node;
}

export function button(className, ...children) {
	const node = el("button", className, ...children);
	node.type = "button";
	return node;
}

// Makes the children of parent match the wanted ones and keeps every element that stays.
// Scroll positions, selected text, open menus, and focus live on those elements.
export function patchChildren(parent, wanted) {
	const current = [...parent.childNodes];
	wanted.forEach((next, i) => {
		const old = current[i];
		if (!old) parent.append(next);
		else if (old.nodeName !== next.nodeName || old.dataset?.key !== next.dataset?.key) old.replaceWith(next);
		else patchNode(old, next);
	});
	for (const extra of current.slice(wanted.length)) extra.remove();
}

function patchNode(old, next) {
	if (old.nodeType === Node.TEXT_NODE) {
		if (old.data !== next.data) old.data = next.data;
		return;
	}
	for (const { name } of [...old.attributes]) {
		if (!next.hasAttribute(name)) old.removeAttribute(name);
	}
	for (const { name, value } of next.attributes) {
		if (old.getAttribute(name) !== value) old.setAttribute(name, value);
	}
	patchChildren(old, [...next.childNodes]);
}
