/** @type {import('tailwindcss').Config} */
export default {
    content: [
        "./*.html",
        "../templates/*.html",
        "./*.js",
    ],
    safelist: [
        // Emitted by the Go renderers, which Tailwind does not scan; its rules
        // in style.css sit in @layer utilities and are dropped if unused.
        'graphviz-svg',
    ],
    theme: {
        extend: {},
    },
    plugins: [],
}