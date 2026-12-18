module Zoo
  class Animal
    def initialize(name)
      @name = name
    end

    def self.create(name)
      new(name)
    end

    def speak
      "..."
    end
  end
end

def helper(x)
  x * 2
end
