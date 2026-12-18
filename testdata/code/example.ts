export interface Shape {
  area(): number;
}

export type ID = string | number;

export enum Color {
  Red,
  Green,
}

export class Circle implements Shape {
  constructor(private r: number) {}

  area(): number {
    return Math.PI * this.r * this.r;
  }

  static unit(): Circle {
    return new Circle(1);
  }
}

export function total(shapes: Shape[]): number {
  return shapes.reduce((s, x) => s + x.area(), 0);
}

export const double = (n: number): number => n * 2;

const helper = function (x: number) {
  return x;
};
