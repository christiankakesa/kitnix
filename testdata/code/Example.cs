using System;

namespace Demo
{
    public interface IShape
    {
        double Area();
    }

    public class Square : IShape
    {
        private readonly double side;

        public Square(double side)
        {
            this.side = side;
        }

        public double Area()
        {
            return side * side;
        }

        public static Square Unit() => new Square(1);
    }

    public enum Kind { A, B }

    public struct Point
    {
        public int X;
    }
}
