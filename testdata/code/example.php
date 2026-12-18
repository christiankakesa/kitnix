<?php

namespace App;

interface Greeter
{
    public function greet(string $name): string;
}

class Hello implements Greeter
{
    public function greet(string $name): string
    {
        return "Hello, $name";
    }

    private static function helper(): void
    {
    }
}

function standalone($x)
{
    return $x * 2;
}

trait Loud
{
    public function shout() {}
}
