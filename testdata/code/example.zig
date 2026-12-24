const std = @import("std");

pub const limit: u32 = 10;

pub const Point = struct {
    x: i32,

    pub fn init(x: i32) Point {
        return .{ .x = x };
    }

    const Kind = enum { a, b };
};

const Value = union(enum) { int: i32, none };

const Failure = error{ Missing, Denied };

pub fn List(comptime T: type) type {
    return struct {
        items: []T,

        pub fn len(self: @This()) usize {
            return self.items.len;
        }
    };
}

extern fn puts(s: [*:0]const u8) c_int;

test "point" {
    const p = Point.init(1);
    try std.testing.expect(p.x == 1);
}
