export const RULER = 20; // how wide a ruler is

// Whether all of a number is on the ruler. It stands to the right of its mark, or on the upright ruler above it.
export const fits = ({ at, says }: { at: number; says: string }, length: number, level: boolean) =>
  level ? at >= RULER && at + 3 + says.length * 7 <= length : at - 3 - says.length * 7 >= RULER;

// The marks of a ruler: numbers at least 56 px apart on the screen, 1, 2 or 5 times a power of ten, and short marks between.
export function ticks(offset: number, zoom: number, length: number): { numbers: { at: number; says: string }[]; marks: number[] } {
  const least = 56 / zoom, ten = 10 ** Math.floor(Math.log10(least)), step = [1, 2, 5, 10].map((n) => n * ten).find((n) => n >= least)!;
  const small = step / (step / ten === 2 ? 4 : 5), first = Math.floor(-offset / zoom / step) * step;
  const numbers: { at: number; says: string }[] = [], marks: number[] = [];
  for (let i = 0; ; i++) {
    const value = first + i * small, at = value * zoom + offset;
    if (at > length) break;
    if (at < 0) continue;
    if (i % Math.round(step / small) === 0) numbers.push({ at, says: String(Math.round(value)) });
    else marks.push(at);
  }
  return { numbers, marks };
}
