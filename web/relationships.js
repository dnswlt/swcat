// Controls of a relationship view. The external view of a system or of a
// domain is described by two params:
//   s=<entity-ref>...  the selected neighbors: systems on a system page,
//                      domains on a domain page. With nothing selected, every
//                      neighbor is covered.
//   detail=<level>     how far into a neighbor the view goes.
// The internal view of a system has one list param:
//   hide=<entity-ref>... the entities it leaves out, each shown as a chip that
//                        brings it back. diagram.js adds to it on shift-click.
import { onConfigRequest } from './url-params.js';

/** Returns the selection after clicking `ref`, given what is selected now. */
export function nextSelection(selected, ref, extend) {
    const isSelected = selected.includes(ref);
    if (extend) {
        // Cmd/Ctrl-click adds to or removes from the selection.
        return isSelected ? selected.filter(s => s !== ref) : selected.concat(ref);
    }
    // A plain click narrows to this one, and clicking the only selected one
    // clears the selection, which covers every neighbor again.
    return isSelected && selected.length === 1 ? [] : [ref];
}

/**
 * Builds the params for a click on a chip or on the detail control. Params that
 * belong to other controls, such as the internal view's labels=, are kept, so
 * that switching views later finds them as they were left.
 */
export function relationshipParams(params, elt, event) {
    const result = {};
    for (const key of new Set(params.keys())) {
        // Names Object.prototype already uses (hasOwnProperty, __proto__, ...)
        // would shadow methods htmx calls on the params, or replace the prototype.
        if (key in Object.prototype) continue;
        result[key] = params.getAll(key);
    }
    const action = elt.dataset.chipAction;
    if (action === 'select') {
        const extend = event?.detail?.triggeringEvent?.metaKey ||
            event?.detail?.triggeringEvent?.ctrlKey;
        result.s = nextSelection(params.getAll('s'), elt.dataset.entityRef, extend);
    } else if (action === 'detail') {
        // Always explicit: the default level differs per view and may change,
        // and a shared link should keep showing what its author saw.
        result.detail = [elt.dataset.detail];
    } else if (action === 'unhide') {
        const ref = elt.dataset.entityRef;
        result.hide = params.getAll('hide').filter(h => h !== ref);
    }
    return result;
}

onConfigRequest(
    (elt) => elt.dataset.chipAction === 'detail' ||
        ((elt.dataset.chipAction === 'select' || elt.dataset.chipAction === 'unhide') &&
            !!elt.dataset.entityRef),
    relationshipParams,
);
