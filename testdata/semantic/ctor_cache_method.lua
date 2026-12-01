local function f()
    local sum=0
    for i=1,1 do
        local rec={x=i,y=10}
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
        rec:missing()
    end
    return sum
end
return f()
